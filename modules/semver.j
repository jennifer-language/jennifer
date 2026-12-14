# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * Strict Semantic Versioning 2.0.0 (https://semver.org): parse, compare,
 * increment, and range-match version numbers - the full surface a package
 * registry or dependency resolver needs. A pure-Jennifer reference module (no
 * Go, no system library): parsing uses the canonical SemVer regex (via the
 * `regex` library); precedence comparison, sorting, and range matching are
 * hand-written Jennifer.
 *
 * Ranges follow the npm / Composer grammar: caret `^1.2.0`, tilde `~1.2`,
 * comparators `>=1.0.0 <2.0.0` (space or comma = AND), OR sets `^1 || ^2`,
 * hyphen ranges `1.2.3 - 2.3.4`, x-ranges `1.x` / `1.2.*`, and `*` for any.
 * A prerelease version satisfies a range only when a comparator in the same
 * clause pins a prerelease at the same `major.minor.patch` (the npm rule).
 * @module semver
 * @example
 * use io;
 * import "semver.j" as semver;
 *
 * def v as semver.Version init semver.parse("1.2.3-rc.1+build.5");
 * io.printf("%t\n", semver.lt($v, semver.parse("1.2.3")));            # true: rc < release
 * io.printf("%t\n", semver.satisfies("1.4.0", "^1.2.0 || >=2.5.0")); # true
 * io.printf("%s\n", semver.maxSatisfying(["1.0.0", "1.4.3", "2.0.0"], "^1.2.0")); # 1.4.3
 */
use strings;
use convert;
use lists;
use regex;

/**
 * A parsed SemVer version: numeric core plus optional prerelease / build tags.
 * @field major {int} the major version
 * @field minor {int} the minor version
 * @field patch {int} the patch version
 * @field prerelease {string} the prerelease tag, or "" if none
 * @field build {string} the build metadata, or "" if none
 */
export def struct Version {
    major as int,
    minor as int,
    patch as int,
    prerelease as string,
    build as string
};

# The official SemVer 2.0.0 grammar as an anchored RE2 pattern with named
# groups: three numeric core parts (no leading zeros), an optional
# dot-separated prerelease (numeric ids have no leading zero; alphanumeric ids
# are free), and an optional dot-separated build.
def const SEMVER as string init "^(?P<major>0|[1-9][0-9]*)\\.(?P<minor>0|[1-9][0-9]*)\\.(?P<patch>0|[1-9][0-9]*)(?:-(?P<prerelease>(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)(?:\\.(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\\+(?P<build>[0-9a-zA-Z-]+(?:\\.[0-9a-zA-Z-]+)*))?$"; # lint-disable: L203

# --- small helpers (private) ---------------------------------------

func sign(n as int) {
    if ($n < 0) {
        return -1;
    }
    if ($n > 0) {
        return 1;
    }
    return 0;
}

# isNum reports whether s is a run of decimal digits.
func isNum(s as string) {
    return regex.matches("^[0-9]+$", $s);
}

func invalid(s as string) {
    throw Error{kind: "value", message: "invalid semver: " + $s};
}

# MAX_PART is the largest major / minor / patch number a Version can hold: one
# below the int maximum. SemVer itself sets no limit, but the parts are ints;
# stopping one short means every valid version sits strictly below the range
# code's infinity sentinel (RANGE_INF, the int maximum), and the `n + 1` that
# builds a caret / tilde upper bound can never overflow - bumping the largest
# part lands exactly on infinity, which is the right "no upper bound".
def const MAX_PART as int init 9223372036854775806;
def const MAX_PART_TEXT as string init "9223372036854775806";

# partFits reports whether a core part's digits (no leading zeros, as the
# grammar guarantees) are at most MAX_PART, compared as text so a number too
# large for an int never reaches convert.toInt.
func partFits(digits as string) {
    if (len($digits) != len(MAX_PART_TEXT)) {
        return len($digits) < len(MAX_PART_TEXT);
    }
    return $digits <= MAX_PART_TEXT;
}

# coreTooLarge reports whether a grammar match has a major / minor / patch number
# above MAX_PART. parse and isValid both apply it after the SemVer grammar, so
# the two can never disagree.
func coreTooLarge(m as regex.Match) {
    return not (partFits($m.groupsNamed["major"]) and partFits($m.groupsNamed["minor"]) and
        partFits($m.groupsNamed["patch"]));
}

# --- parse / validate / format (exported) --------------------------

/**
 * Parse a version string into a Version.
 * @param s {string} the version text (e.g. "1.2.3-rc.1+build.5")
 * @return {Version} the parsed version
 * @throws {Error} when s is not a valid SemVer 2.0.0 string
 */
export func parse(s as string) as Version {
    def m as regex.Match init regex.find(SEMVER, $s);
    if ($m.start < 0) {
        invalid($s);
    }
    if (coreTooLarge($m)) {
        throw Error{
            kind: "value",
            message: "invalid semver: " + $s + " (a major / minor / patch number exceeds " +
                MAX_PART_TEXT + ")"
        };
    }
    # Every named group is present in groupsNamed even when it did not
    # participate (an absent prerelease / build reads as "").
    return Version{
        major: convert.toInt($m.groupsNamed["major"]),
        minor: convert.toInt($m.groupsNamed["minor"]),
        patch: convert.toInt($m.groupsNamed["patch"]),
        prerelease: $m.groupsNamed["prerelease"],
        build: $m.groupsNamed["build"]
    };
}

/**
 * Report whether a string is a valid SemVer 2.0.0 version.
 * @param s {string} the candidate version text
 * @return {bool} true exactly when `parse(s)` succeeds
 */
export func isValid(s as string) as bool {
    if (not regex.matches(SEMVER, $s)) {
        return false;
    }
    # A string shorter than MAX_PART_TEXT cannot hold a core number above
    # MAX_PART, so the grammar alone decides it - no Match to build and bind.
    if (len($s) < len(MAX_PART_TEXT)) {
        return true;
    }
    return not coreTooLarge(regex.find(SEMVER, $s));
}

/**
 * Render a Version back to its canonical string form.
 * @param v {Version} the version to format
 * @return {string} the "major.minor.patch[-prerelease][+build]" text
 */
export func toString(v as Version) as string {
    def out as string init "{$v.major}.{$v.minor}.{$v.patch}";
    if (len($v.prerelease) > 0) {
        $out = $out + "-" + $v.prerelease;
    }
    if (len($v.build) > 0) {
        $out = $out + "+" + $v.build;
    }
    return $out;
}

# --- comparison (exported) -----------------------------------------

# compareStr does an ASCII-lexical comparison of two identifier strings. SemVer
# identifiers are ASCII-only (the grammar's [0-9a-zA-Z-]), so the language's
# string ordering (UTF-8 byte / code-point order) is exactly the lexical rule -
# no per-char split / bytes conversion is needed. This sits on the comparison
# hot path (every prerelease identifier pair in a sort or range match).
func compareStr(a as string, b as string) {
    if ($a < $b) {
        return -1;
    }
    if ($a > $b) {
        return 1;
    }
    return 0;
}

# compareIdent compares one prerelease identifier: numeric ids rank below
# alphanumeric ids; numeric ids compare numerically, alphanumeric lexically.
func compareIdent(a as string, b as string) {
    def an as bool init isNum($a);
    def bn as bool init isNum($b);
    if ($an and $bn) {
        # Numeric ids have no leading zeros (the grammar forbids them), so the
        # shorter one is smaller and equal lengths order as text. Comparing the
        # digits directly keeps identifiers of any size exact - SemVer sets no
        # limit on them, and they never pass through an int.
        if (len($a) != len($b)) {
            return sign(len($a) - len($b));
        }
        return compareStr($a, $b);
    }
    if ($an and not $bn) {
        return -1;
    }
    if (not $an and $bn) {
        return 1;
    }
    return compareStr($a, $b);
}

# comparePre compares two non-empty prerelease strings field by field; a
# longer run of otherwise-equal fields ranks higher.
func comparePre(a as string, b as string) {
    if ($a == $b) {
        return 0;
    }
    def ai as list of string init strings.split($a, ".");
    def bi as list of string init strings.split($b, ".");
    def n as int init len($ai);
    if (len($bi) < $n) {
        $n = len($bi);
    }
    def i as int init 0;
    while ($i < $n) {
        def c as int init compareIdent($ai[$i], $bi[$i]);
        if (not ($c == 0)) {
            return $c;
        }
        $i = $i + 1;
    }
    if (len($ai) < len($bi)) {
        return -1;
    }
    if (len($ai) > len($bi)) {
        return 1;
    }
    return 0;
}

/**
 * Compare two versions by SemVer precedence: numeric core, then a prerelease
 * ranks below its release, then prerelease fields. Build metadata is ignored.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {int} -1 if a < b, 0 if equal, 1 if a > b
 */
export func compare(a as Version, b as Version) as int {
    if (not ($a.major == $b.major)) {
        if ($a.major < $b.major) {
            return -1;
        }
        return 1;
    }
    if (not ($a.minor == $b.minor)) {
        if ($a.minor < $b.minor) {
            return -1;
        }
        return 1;
    }
    if (not ($a.patch == $b.patch)) {
        if ($a.patch < $b.patch) {
            return -1;
        }
        return 1;
    }
    def ap as bool init len($a.prerelease) > 0;
    def bp as bool init len($b.prerelease) > 0;
    if ($ap and not $bp) {
        return -1;
    }
    if (not $ap and $bp) {
        return 1;
    }
    if (not $ap and not $bp) {
        return 0;
    }
    return comparePre($a.prerelease, $b.prerelease);
}

/**
 * Report whether a orders before b.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a < b by SemVer precedence
 */
export func lt(a as Version, b as Version) as bool {
    return compare($a, $b) < 0;
}
/**
 * Report whether a and b have equal precedence (build metadata ignored).
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a and b compare equal
 */
export func eq(a as Version, b as Version) as bool {
    return compare($a, $b) == 0;
}
/**
 * Report whether a orders after b.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a > b by SemVer precedence
 */
export func gt(a as Version, b as Version) as bool {
    return compare($a, $b) > 0;
}
/**
 * Report whether a orders at or before b.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a <= b
 */
export func lte(a as Version, b as Version) as bool {
    return compare($a, $b) <= 0;
}
/**
 * Report whether a orders at or after b.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a >= b
 */
export func gte(a as Version, b as Version) as bool {
    return compare($a, $b) >= 0;
}
/**
 * Report whether a and b differ in precedence.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {bool} true when a and b are not equal
 */
export func neq(a as Version, b as Version) as bool {
    return not (compare($a, $b) == 0);
}

# --- classification + increment (exported) -------------------------

/**
 * Report whether the version carries a prerelease tag.
 * @param v {Version} the version to classify
 * @return {bool} true when a prerelease tag is present
 */
export func isPrerelease(v as Version) as bool {
    return len($v.prerelease) > 0;
}

/**
 * Report whether the version is stable: a released (major >= 1) version with no
 * prerelease tag. A 0.y.z version is unstable by SemVer convention.
 * @param v {Version} the version to classify
 * @return {bool} true when major >= 1 and there is no prerelease tag
 */
export func isStable(v as Version) as bool {
    return $v.major >= 1 and len($v.prerelease) == 0;
}

/**
 * The kind of change from a to b: "major", "minor", "patch", "prerelease" (only
 * the prerelease tag differs), or "" when the two are equal. The highest-order
 * difference wins.
 * @param a {Version} the left version
 * @param b {Version} the right version
 * @return {string} the release-type difference
 */
export func diff(a as Version, b as Version) as string {
    if (not ($a.major == $b.major)) {
        return "major";
    }
    if (not ($a.minor == $b.minor)) {
        return "minor";
    }
    if (not ($a.patch == $b.patch)) {
        return "patch";
    }
    if (not ($a.prerelease == $b.prerelease)) {
        return "prerelease";
    }
    return "";
}

# bumped returns part + 1, or throws when the part is already MAX_PART (the
# result would not be a valid version).
func bumped(part as int, which as string) {
    if ($part >= MAX_PART) {
        throw Error{
            kind: "value",
            message: "semver: cannot increment " + $which + " past " + MAX_PART_TEXT
        };
    }
    return $part + 1;
}

/**
 * Bump the major version, resetting minor / patch and clearing the tags.
 * @param v {Version} the starting version
 * @return {Version} a new version with major + 1 and minor = patch = 0
 */
export func incMajor(v as Version) as Version {
    return Version{major: bumped($v.major, "major"), minor: 0, patch: 0, prerelease: "", build: ""};
}
/**
 * Bump the minor version, resetting patch and clearing the tags.
 * @param v {Version} the starting version
 * @return {Version} a new version with minor + 1 and patch = 0
 */
export func incMinor(v as Version) as Version {
    return Version{
        major: $v.major,
        minor: bumped($v.minor, "minor"),
        patch: 0,
        prerelease: "",
        build: ""
    };
}
/**
 * Bump the patch version, clearing the tags.
 * @param v {Version} the starting version
 * @return {Version} a new version with patch + 1
 */
export func incPatch(v as Version) as Version {
    def next as int init bumped($v.patch, "patch");
    return Version{major: $v.major, minor: $v.minor, patch: $next, prerelease: "", build: ""};
}

# --- sort (exported) -----------------------------------------------

/**
 * Return a new list ordered ascending by SemVer precedence (a stable sort,
 * O(n log n) comparisons).
 * @param vs {list of Version} the versions to order
 * @return {list of Version} a new list sorted ascending
 */
export func sort(vs as list of Version) as list of Version {
    return lists.sortBy($vs, sortKey);
}

# sortKey is a string that orders like compare(): the three core numbers padded
# to 19 digits, then "!" for a release, or each prerelease identifier after a
# space (" " < "!" puts a prerelease below its release, and a shorter run of
# equal identifiers first). A numeric identifier is "N" + its 8-digit length +
# its digits, an alphanumeric one "S" + its text, so numeric ones rank below
# alphanumeric ones and compare by value. The key is built once per version,
# so sort costs O(n) key builds plus a native sort.
func sortKey(v as Version) {
    def parts as list of string init [pad19($v.major), pad19($v.minor), pad19($v.patch)];
    if ($v.prerelease == "") {
        $parts[] = "!";
    } else {
        for (def id in strings.split($v.prerelease, ".")) {
            if (isNum($id)) {
                $parts[] = " N" + zeroPad(len($id), 8) + $id;
            } else {
                $parts[] = " S" + $id;
            }
        }
    }
    return strings.join($parts);
}

func pad19(n as int) {
    return zeroPad($n, 19);
}

# zeroPad renders a non-negative n with leading zeros to width digits.
func zeroPad(n as int, width as int) {
    def t as string init convert.toString($n);
    if (len($t) >= $width) {
        return $t;
    }
    return strings.replicate("0", $width - len($t)) + $t;
}

/**
 * Return a new list ordered descending by SemVer precedence (highest first).
 * @param vs {list of Version} the versions to order
 * @return {list of Version} a new list sorted descending
 */
export func rsort(vs as list of Version) as list of Version {
    return lists.reverse(sort($vs));
}

# --- ranges (private machinery) ------------------------------------

# A partial numeric core plus how many components the text specified (1-3).
# Missing / wildcard components read as 0; count drives the caret / tilde /
# x-range upper-bound rules.
def struct Core {
    major as int,
    minor as int,
    patch as int,
    count as int
};

# relVersion builds a plain release Version (no prerelease / build).
func relVersion(major as int, minor as int, patch as int) {
    return Version{major: $major, minor: $minor, patch: $patch, prerelease: "", build: ""};
}

# isWild reports whether an operand means "any": empty, *, x, X, or "any".
func isWild(s as string) {
    def t as string init strings.trim($s);
    return $t == "" or $t == "*" or $t == "x" or $t == "X" or $t == "any";
}

# parseCore reads the numeric core of a version / range operand, stopping at the
# first non-numeric component (a wildcard or the prerelease / build suffix).
# count is how many numeric components were consumed (0-3). Its callers take
# operands operandValid accepted; a part over MAX_PART still throws "value"
# rather than reaching convert.toInt.
func parseCore(s as string) {
    def core as Core init Core{major: 0, minor: 0, patch: 0, count: 0};
    def base as string init $s;
    def dash as int init strings.indexOf($base, "-");
    if ($dash >= 0) {
        $base = $base[..$dash];
    }
    def plus as int init strings.indexOf($base, "+");
    if ($plus >= 0) {
        $base = $base[..$plus];
    }
    def idx as int init 0;
    for (def part in strings.split($base, ".")) {
        if ($idx >= 3 or not isNum($part)) {
            break;
        }
        if (not partFits($part)) {
            invalid($s);
        }
        def n as int init convert.toInt($part);
        if ($idx == 0) {
            $core.major = $n;
        } elseif ($idx == 1) {
            $core.minor = $n;
        } else {
            $core.patch = $n;
        }
        $core.count = $idx + 1;
        $idx = $idx + 1;
    }
    return $core;
}

# coreLower is the inclusive lower bound of a partial operand: its numbers with
# the missing parts 0 (see lowerBound for 0.0.0).
func coreLower(core as Core) {
    return lowerBound(relVersion($core.major, $core.minor, $core.patch));
}

# lowerBound turns an inclusive lower bound of release 0.0.0 into the floor,
# 0.0.0-0: like npm, `>=0.0.0` (and `>=0`, `^0.0`, `0.x`, `*`) is no lower bound
# at all, so a comparator in the same clause can still pin a 0.0.0 prerelease.
func lowerBound(v as Version) {
    if ($v.major == 0 and $v.minor == 0 and $v.patch == 0 and $v.prerelease == "") {
        return floorVersion();
    }
    return $v;
}

# carried builds the release major.minor.patch after a `+ 1` on one part: a part
# past MAX_PART carries into the next one up (no valid version has it), and a
# major past MAX_PART is infinity. Every caller adds 1 to at most one part, so
# the carries never overflow.
func carried(major as int, minor as int, patch as int) {
    def ma as int init $major;
    def mi as int init $minor;
    def pa as int init $patch;
    if ($pa > MAX_PART) {
        $mi = $mi + 1;
        $pa = 0;
    }
    if ($mi > MAX_PART) {
        $ma = $ma + 1;
        $mi = 0;
        $pa = 0;
    }
    if ($ma > MAX_PART) {
        return infVersion();
    }
    return relVersion($ma, $mi, $pa);
}

# nextRelease is the smallest release above the release core of v.
func nextRelease(v as Version) {
    return carried($v.major, $v.minor, $v.patch + 1);
}

# caretUpper is the exclusive upper bound of a caret range: it bumps the
# left-most non-zero component, widening a partial "^0" per npm semantics.
# ^1.2.3 -> <2.0.0, ^0.2.3 -> <0.3.0, ^0.0.3 -> <0.0.4, ^0.0 -> <0.1.0, ^0 -> <1.0.0.
# An all-wildcard operand (`^*`) has no upper bound (infinity).
func caretUpper(core as Core) {
    if ($core.count == 0) {
        return infVersion();
    }
    if ($core.major > 0) {
        return carried($core.major + 1, 0, 0);
    }
    if ($core.minor > 0) {
        return carried(0, $core.minor + 1, 0);
    }
    if ($core.count >= 3) {
        return carried(0, 0, $core.patch + 1);
    }
    if ($core.count == 2) {
        return relVersion(0, 1, 0);
    }
    return relVersion(1, 0, 0);
}

# tildeUpper is the exclusive upper bound of a tilde range and of a bare partial
# / x-range: a specified minor allows patch moves, else major moves. ~1.2.3 /
# ~1.2 / 1.2 / 1.2.x -> <1.3.0; ~1 / 1 / 1.x -> <2.0.0. An all-wildcard operand
# has no upper bound (infinity).
func tildeUpper(core as Core) {
    if ($core.count == 0) {
        return infVersion();
    }
    if ($core.count >= 2) {
        return carried($core.major, $core.minor + 1, 0);
    }
    return carried($core.major + 1, 0, 0);
}

# preFloor is the lowest prerelease of v's release core (X.Y.Z-0): the exclusive
# upper bound npm writes for a caret, tilde or partial operand (`^1.2.3` is
# `<2.0.0-0`), so no prerelease of the bound's release is inside the range.
# Infinity stays infinity.
func preFloor(v as Version) {
    if (isInf($v)) {
        return $v;
    }
    return Version{major: $v.major, minor: $v.minor, patch: $v.patch, prerelease: "0", build: ""};
}

# operandOf strips a leading comparator operator (^ ~ >= <= > < =) off a token.
func operandOf(c as string) {
    def s as string init strings.trim($c);
    if (strings.startsWith($s, ">=") or strings.startsWith($s, "<=")) {
        return $s[2..];
    }
    if (strings.startsWith($s, "^") or strings.startsWith($s, "~") or
        strings.startsWith($s, ">") or strings.startsWith($s, "<") or strings.startsWith($s, "=")) {
        return $s[1..];
    }
    return $s;
}

# isBareOperator reports whether a token is a comparator operator with no
# operand attached.
func isBareOperator(t as string) {
    return $t == ">=" or $t == "<=" or $t == ">" or $t == "<" or $t == "=" or $t == "^" or
        $t == "~";
}

# tokenize splits a clause into comparators on whitespace or commas, then
# rejoins a bare operator with the operand that follows it: `>= 1.2.3` tokenizes
# to `>=` + `1.2.3` but means `>=1.2.3`, not the wildcard operator plus an exact
# `1.2.3`.
func tokenize(clause as string) {
    def spaced as string init strings.replace($clause, ",", " ");
    def raw as list of string init [];
    for (def tok in strings.split($spaced, " ")) {
        def t as string init strings.trim($tok);
        if (not ($t == "")) {
            $raw[] = $t;
        }
    }
    def out as list of string init [];
    def i as int init 0;
    while ($i < len($raw)) {
        def t as string init $raw[$i];
        if (isBareOperator($t) and $i + 1 < len($raw)) {
            $out[] = $t + $raw[$i + 1];
            $i = $i + 2;
        } else {
            $out[] = $t;
            $i = $i + 1;
        }
    }
    return $out;
}

# --- ranges (exported) ---------------------------------------------

/**
 * Report whether a concrete version satisfies a range. The range grammar is the
 * npm / Composer set: caret `^1.2.0`, tilde `~1.2`, comparators
 * `>=1.0.0 <2.0.0` (space or comma = AND), OR sets `^1 || ^2`, hyphen ranges
 * `1.2.3 - 2.3.4`, x-ranges `1.x` / `1.2.*`, and `*` / `""` / `"any"` for any
 * release. A prerelease version matches only when a comparator in the same
 * clause pins a prerelease at the same major.minor.patch. An invalid version
 * never satisfies anything; an invalid range (see `validRange`) throws.
 * @param version {string} the concrete version to test (e.g. "1.4.0")
 * @param range {string} the range expression
 * @return {bool} true when version satisfies range
 * @throws {Error} kind "value" when the range is not valid
 */
export func satisfies(version as string, range as string) as bool {
    checkRange($range);
    def v as Version init parseOrNone($version);
    if ($v.major < 0) {
        return false;
    }
    return satisfiesVer($v, rangeToIntervals($range));
}

# parseOrNone parses a version with one regex pass, or returns a Version with
# major -1 when s is not valid (callers that skip invalid versions test it).
func parseOrNone(s as string) {
    def m as regex.Match init regex.find(SEMVER, $s);
    if ($m.start < 0 or coreTooLarge($m)) {
        return Version{major: -1, minor: 0, patch: 0, prerelease: "", build: ""};
    }
    return Version{
        major: convert.toInt($m.groupsNamed["major"]),
        minor: convert.toInt($m.groupsNamed["minor"]),
        patch: convert.toInt($m.groupsNamed["patch"]),
        prerelease: $m.groupsNamed["prerelease"],
        build: $m.groupsNamed["build"]
    };
}

# satisfiesVer tests a parsed Version against a range already reduced to its
# intervals (rangeToIntervals), so a caller testing many versions parses the
# range once. A version satisfies a clause when it lies in the clause's
# interval and, for a prerelease, the clause pins its major.minor.patch.
func satisfiesVer(v as Version, ivs as list of Interval) {
    def pre as bool init len($v.prerelease) > 0;
    for (def iv in $ivs) {
        if (inInterval($v, $iv) and (not $pre or lists.contains($iv.pins, tupleStr($v)))) {
            return true;
        }
    }
    return false;
}

# inInterval reports whether v lies between the interval's bounds.
func inInterval(v as Version, iv as Interval) {
    def cl as int init compare($v, $iv.lo);
    if ($cl < 0 or ($cl == 0 and not $iv.loIncl)) {
        return false;
    }
    def ch as int init compare($v, $iv.hi);
    return $ch < 0 or ($ch == 0 and $iv.hiIncl);
}

# operandValid is the one grammar of a range operand (a comparator's version, a
# hyphen bound): a wildcard (`*`, `x`, `X`, `any`), a full SemVer version (its
# prerelease and build included), or a partial / x-range of one to three
# dot-separated parts, each a number without leading zeros or a wildcard, with
# no number after a wildcard and no prerelease or build. Every number is at most
# MAX_PART. validRange applies it, and satisfies and the range algebra evaluate
# only ranges it accepted.
func operandValid(p as string) {
    def t as string init strings.trim($p);
    if (isWild($t) or isValid($t)) {
        return true;
    }
    def parts as list of string init strings.split($t, ".");
    if (len($parts) > 3) {
        return false;
    }
    def wild as bool init false;
    for (def part in $parts) {
        if ($part == "*" or $part == "x" or $part == "X") {
            $wild = true;
        } elseif ($wild or not regex.matches("^(0|[1-9][0-9]*)$", $part) or not partFits($part)) {
            return false;
        }
    }
    return true;
}

# comparatorValid checks one comparator token: a wildcard, or an optional
# operator (`^ ~ >= <= > < =`) and an operand operandValid accepts. An operator
# needs an operand (`<` alone is not a comparator).
func comparatorValid(c as string) {
    def s as string init strings.trim($c);
    if (isWild($s)) {
        return true;
    }
    def operand as string init strings.trim(operandOf($s));
    if ($operand == "") {
        return false;
    }
    return operandValid($operand);
}

# checkRange throws kind "value" for a range validRange rejects.
func checkRange(range as string) {
    if (not validRange($range)) {
        throw Error{kind: "value", message: "invalid semver range: " + $range};
    }
}

/**
 * Report whether a range expression is well-formed (parseable). Does not
 * evaluate it against any version. Each operand is a full SemVer version, a
 * wildcard, or a partial / x-range of one to three parts (numbers without
 * leading zeros, at most 9223372036854775806, and wildcards only after them:
 * `1.x` but not `1.x.3`); a prerelease or build needs all three numbers.
 * @param range {string} the range expression
 * @return {bool} true when the range is valid
 */
export func validRange(range as string) as bool {
    def r as string init strings.trim($range);
    if ($r == "" or $r == "*" or $r == "any") {
        return true;
    }
    for (def clause in strings.split($r, "||")) {
        def cl as string init strings.trim($clause);
        if (not ($cl == "")) {
            if (strings.contains($cl, " - ")) {
                def idx as int init strings.indexOf($cl, " - ");
                def a as string init strings.trim($cl[..$idx]);
                def b as string init strings.trim($cl[$idx + 3..]);
                if (not operandValid($a) or not operandValid($b)) {
                    return false;
                }
            } else {
                def comps as list of string init tokenize($cl);
                if (len($comps) == 0) {
                    return false;
                }
                for (def c in $comps) {
                    if (not comparatorValid($c)) {
                        return false;
                    }
                }
            }
        }
    }
    return true;
}

/**
 * Pick the highest version from a list that satisfies the range. Versions that
 * are not valid SemVer are skipped. Returns "" when none match.
 * @param versions {list of string} the candidate versions
 * @param range {string} the range expression
 * @return {string} the highest satisfying version, or "" if none match
 * @throws {Error} kind "value" when the range is not valid
 */
export func maxSatisfying(versions as list of string, range as string) as string {
    checkRange($range);
    def ivs as list of Interval init rangeToIntervals($range);
    def chosen as string init "";
    def have as bool init false;
    def bestVer as Version;
    for (def ver in $versions) {
        def parsed as Version init parseOrNone($ver);
        if ($parsed.major >= 0) {
            if (satisfiesVer($parsed, $ivs) and (not $have or compare($parsed, $bestVer) > 0)) {
                $bestVer = $parsed;
                $chosen = $ver;
                $have = true;
            }
        }
    }
    return $chosen;
}

/**
 * Pick the lowest version from a list that satisfies the range. Versions that
 * are not valid SemVer are skipped. Returns "" when none match.
 * @param versions {list of string} the candidate versions
 * @param range {string} the range expression
 * @return {string} the lowest satisfying version, or "" if none match
 * @throws {Error} kind "value" when the range is not valid
 */
export func minSatisfying(versions as list of string, range as string) as string {
    checkRange($range);
    def ivs as list of Interval init rangeToIntervals($range);
    def chosen as string init "";
    def have as bool init false;
    def lowVer as Version;
    for (def ver in $versions) {
        def parsed as Version init parseOrNone($ver);
        if ($parsed.major >= 0) {
            if (satisfiesVer($parsed, $ivs) and (not $have or compare($parsed, $lowVer) < 0)) {
                $lowVer = $parsed;
                $chosen = $ver;
                $have = true;
            }
        }
    }
    return $chosen;
}

# --- lenient input (exported) --------------------------------------

/**
 * Extract a version from a loose string - a git tag, a partial, or text with a
 * version-like run - and return canonical `major.minor.patch` (missing parts are
 * 0). Handles a leading `v` and surrounding noise. Returns "" when no numeric
 * core is found, or when a number in the first one found is above
 * 9223372036854775806 (no valid version holds it). `coerce("v1.2.3")` ->
 * "1.2.3", `coerce("1.2")` -> "1.2.0".
 * @param s {string} the loose text
 * @return {string} a canonical version, or "" if none was found
 */
export func coerce(s as string) as string {
    def m as regex.Match init regex.find(
        "(?P<maj>[0-9]+)(?:\\.(?P<min>[0-9]+))?(?:\\.(?P<pat>[0-9]+))?",
        $s);
    if ($m.start < 0) {
        return "";
    }
    def parts as list of string init [];
    for (def name in ["maj", "min", "pat"]) {
        # Leading zeros go (`007` -> 7); a number above MAX_PART is compared as
        # text, so it never reaches convert.toInt and its "convert" error.
        def digits as string init strings.trimLeftSet($m.groupsNamed[$name], "0");
        if ($digits == "") {
            $digits = "0";
        }
        if (not partFits($digits)) {
            return "";
        }
        $parts[] = $digits;
    }
    return strings.join($parts, ".");
}

/**
 * Normalise a version string: trim whitespace and a leading `=` / `v`, then
 * return the canonical form if it is a valid full version, else "". Strict
 * (unlike `coerce`): `clean("v1.2.3")` -> "1.2.3", but `clean("1.2")` -> "".
 * @param s {string} the version text
 * @return {string} the canonical version, or "" if not valid
 */
export func clean(s as string) as string {
    def t as string init strings.trim($s);
    if (strings.startsWith($t, "=")) {
        $t = strings.trim($t[1..]);
    }
    if (strings.startsWith($t, "v") or strings.startsWith($t, "V")) {
        $t = $t[1..];
    }
    if (isValid($t)) {
        return toString(parse($t));
    }
    return "";
}

# --- range algebra (private): prerelease-precise intervals ----------
# Each OR-clause reduces to an interval with full-version bounds and inclusivity
# flags [lo(loIncl), hi(hiIncl)], plus `pins`: the major.minor.patch tuples at
# which the clause admits prereleases (npm's rule - a prerelease is in range only
# when a comparator pins one at its tuple). Full-version bounds + pins make the
# algebra prerelease-precise, not just release-space.
# RANGE_INF is the infinity sentinel for unbounded interval ends: the int
# maximum, strictly above every valid version's parts (see MAX_PART).
def const RANGE_INF as int init 9223372036854775807;

def struct Interval {
    lo as Version,
    loIncl as bool,
    hi as Version,
    hiIncl as bool,
    pins as list of string
};

# floorVersion is the lowest version of all, 0.0.0-0: an interval with no
# lower bound starts here, so `<=0.0.0-1` still holds 0.0.0-0 and 0.0.0-1.
func floorVersion() {
    return Version{major: 0, minor: 0, patch: 0, prerelease: "0", build: ""};
}
func infVersion() {
    return relVersion(RANGE_INF, 0, 0);
}
func isInf(v as Version) {
    return $v.major == RANGE_INF;
}
func releaseCore(v as Version) {
    return relVersion($v.major, $v.minor, $v.patch);
}

# tupleStr is the "major.minor.patch" key used to pin a prerelease tuple.
func tupleStr(v as Version) {
    return "{$v.major}.{$v.minor}.{$v.patch}";
}

# pinList is [tuple] when a full operand carries a prerelease, else [].
func pinList(op as string) {
    def out as list of string init [];
    if (isValid($op)) {
        def v as Version init parse($op);
        if (len($v.prerelease) > 0) {
            $out[] = tupleStr($v);
        }
    }
    return $out;
}
# preMin is the smallest prerelease at a tuple ("X.Y.Z-0").
func preMin(t as string) {
    return preFloor(parse($t));
}

# span builds an interval with no pins.
func span(lo as Version, loIncl as bool, hi as Version, hiIncl as bool) {
    def none as list of string init [];
    return Interval{lo: $lo, loIncl: $loIncl, hi: $hi, hiIncl: $hiIncl, pins: $none};
}
func fullInterval() {
    return span(floorVersion(), true, infVersion(), true);
}
func emptyInterval() {
    return span(infVersion(), false, floorVersion(), false);
}

# boundGe / boundGt / boundLe / boundLt / boundEq turn one comparator into a
# one-sided (or point) interval, honouring prerelease operands and inclusivity.
# A partial operand reads the npm way: `>1.2` is `>=1.3.0`, `<=1.2` is
# `<1.3.0-0`, `<1.2` is `<1.2.0-0`; an all-wildcard one (`x.x`) is any version
# for `>=` / `<=` / `=` and none for `>` / `<`.
func boundGe(op as string) {
    def o as string init strings.trim($op);
    if (isValid($o)) {
        return Interval{
            lo: lowerBound(parse($o)),
            loIncl: true,
            hi: infVersion(),
            hiIncl: true,
            pins: pinList($o)
        };
    }
    return span(coreLower(parseCore($o)), true, infVersion(), true);
}
func boundGt(op as string) {
    def o as string init strings.trim($op);
    if (isValid($o)) {
        return Interval{
            lo: parse($o),
            loIncl: false,
            hi: infVersion(),
            hiIncl: true,
            pins: pinList($o)
        };
    }
    def core as Core init parseCore($o);
    if ($core.count == 0) {
        return emptyInterval();
    }
    def lo as Version init tildeUpper($core);
    return span($lo, not isInf($lo), infVersion(), true);
}
func boundLe(op as string) {
    def o as string init strings.trim($op);
    if (isValid($o)) {
        return Interval{
            lo: floorVersion(),
            loIncl: true,
            hi: parse($o),
            hiIncl: true,
            pins: pinList($o)
        };
    }
    def core as Core init parseCore($o);
    if ($core.count == 0) {
        return fullInterval();
    }
    return span(floorVersion(), true, preFloor(tildeUpper($core)), false);
}
func boundLt(op as string) {
    def o as string init strings.trim($op);
    if (isValid($o)) {
        return Interval{
            lo: floorVersion(),
            loIncl: true,
            hi: parse($o),
            hiIncl: false,
            pins: pinList($o)
        };
    }
    return span(floorVersion(), true, preFloor(coreLower(parseCore($o))), false);
}
func boundEq(op as string) {
    def o as string init strings.trim($op);
    if (isWild($o)) {
        return fullInterval();
    }
    if (isValid($o)) {
        def v as Version init parse($o);
        return Interval{lo: $v, loIncl: true, hi: $v, hiIncl: true, pins: pinList($o)};
    }
    def core as Core init parseCore($o);
    if ($core.count == 0) {
        return fullInterval();
    }
    return span(coreLower($core), true, preFloor(tildeUpper($core)), false);
}

# boundUp is a caret (caret true) or tilde range: from the operand (its
# prerelease kept and pinned) up to the exclusive caret / tilde bound.
func boundUp(operand as string, caret as bool) {
    def core as Core init parseCore($operand);
    def hi as Version init tildeUpper($core);
    if ($caret) {
        $hi = caretUpper($core);
    }
    if (isValid($operand)) {
        return Interval{
            lo: lowerBound(parse($operand)),
            loIncl: true,
            hi: preFloor($hi),
            hiIncl: false,
            pins: pinList($operand)
        };
    }
    return span(coreLower($core), true, preFloor($hi), false);
}

func comparatorInterval(c as string) {
    def s as string init strings.trim($c);
    if (isWild($s)) {
        return fullInterval();
    }
    if (strings.startsWith($s, "^")) {
        return boundUp($s[1..], true);
    }
    if (strings.startsWith($s, "~")) {
        return boundUp($s[1..], false);
    }
    if (strings.startsWith($s, ">=")) {
        return boundGe($s[2..]);
    }
    if (strings.startsWith($s, "<=")) {
        return boundLe($s[2..]);
    }
    if (strings.startsWith($s, ">")) {
        return boundGt($s[1..]);
    }
    if (strings.startsWith($s, "<")) {
        return boundLt($s[1..]);
    }
    if (strings.startsWith($s, "=")) {
        return boundEq($s[1..]);
    }
    return boundEq($s);
}

# intersectIntervals ANDs two intervals (tighter lo, tighter hi, unioned pins).
func intersectIntervals(a as Interval, b as Interval) {
    def lo as Version init $a.lo;
    def loIncl as bool init $a.loIncl;
    def cl as int init compare($b.lo, $a.lo);
    if ($cl > 0) {
        $lo = $b.lo;
        $loIncl = $b.loIncl;
    } elseif ($cl == 0) {
        $loIncl = $a.loIncl and $b.loIncl;
    }
    def hi as Version init $a.hi;
    def hiIncl as bool init $a.hiIncl;
    def ch as int init compare($b.hi, $a.hi);
    if ($ch < 0) {
        $hi = $b.hi;
        $hiIncl = $b.hiIncl;
    } elseif ($ch == 0) {
        $hiIncl = $a.hiIncl and $b.hiIncl;
    }
    def pins as list of string init lists.concat($a.pins, $b.pins);
    return Interval{lo: $lo, loIncl: $loIncl, hi: $hi, hiIncl: $hiIncl, pins: $pins};
}

func intervalEmpty(iv as Interval) {
    def c as int init compare($iv.lo, $iv.hi);
    if ($c > 0) {
        return true;
    }
    if ($c == 0) {
        return not ($iv.loIncl and $iv.hiIncl);
    }
    return false;
}

# intervalHasRelease reports whether a release version lies in the interval.
func intervalHasRelease(iv as Interval) {
    if (intervalEmpty($iv)) {
        return false;
    }
    def cand as Version init $iv.lo;
    if (len($iv.lo.prerelease) > 0) {
        $cand = releaseCore($iv.lo);
    } elseif (not $iv.loIncl) {
        $cand = nextRelease($iv.lo);
    }
    if (isInf($cand)) {
        return false;
    }
    def hc as int init compare($cand, $iv.hi);
    return $hc < 0 or ($iv.hiIncl and $hc == 0);
}

# clauseToInterval reduces one AND-clause to its interval. A hyphen range
# `A - B` runs from A (a full A keeps its prerelease) to B inclusive, or below
# the next release of a partial B (`1.2.3 - 2.3` is `<2.4.0-0`), with no upper
# bound for a wildcard B.
func clauseToInterval(clause as string) {
    def cl as string init strings.trim($clause);
    if (strings.contains($cl, " - ")) {
        def idx as int init strings.indexOf($cl, " - ");
        def aStr as string init strings.trim($cl[..$idx]);
        def bStr as string init strings.trim($cl[$idx + 3..]);
        def lo as Version init coreLower(parseCore($aStr));
        if (isValid($aStr)) {
            $lo = lowerBound(parse($aStr));
        }
        def hi as Version init preFloor(tildeUpper(parseCore($bStr)));
        def hiIncl as bool init isInf($hi);
        if (isValid($bStr)) {
            $hi = parse($bStr);
            $hiIncl = true;
        }
        def pins as list of string init pinList($aStr);
        for (def p in pinList($bStr)) {
            $pins[] = $p;
        }
        return Interval{lo: $lo, loIncl: true, hi: $hi, hiIncl: $hiIncl, pins: $pins};
    }
    def iv as Interval init fullInterval();
    for (def c in tokenize($cl)) {
        $iv = intersectIntervals($iv, comparatorInterval($c));
    }
    return $iv;
}

func rangeToIntervals(range as string) {
    def out as list of Interval init [];
    def r as string init strings.trim($range);
    if ($r == "" or $r == "*" or $r == "any") {
        $out[] = fullInterval();
        return $out;
    }
    for (def clause in strings.split($r, "||")) {
        def cl as string init strings.trim($clause);
        if (not ($cl == "")) {
            def iv as Interval init clauseToInterval($cl);
            if (not intervalEmpty($iv)) {
                $out[] = $iv;
            }
        }
    }
    return $out;
}

# --- interval cover (private, for subset) --------------------------

func loCovers(m as Interval, iv as Interval) {
    def c as int init compare($m.lo, $iv.lo);
    if ($c < 0) {
        return true;
    }
    if ($c == 0) {
        return $m.loIncl or not $iv.loIncl;
    }
    return false;
}
func hiCovers(m as Interval, iv as Interval) {
    def c as int init compare($m.hi, $iv.hi);
    if ($c > 0) {
        return true;
    }
    if ($c == 0) {
        return $m.hiIncl or not $iv.hiIncl;
    }
    return false;
}
func insertByLo(sorted as list of Interval, iv as Interval) {
    def out as list of Interval init [];
    def placed as bool init false;
    for (def w in $sorted) {
        if (not $placed and compare($iv.lo, $w.lo) < 0) {
            $out[] = $iv;
            $placed = true;
        }
        $out[] = $w;
    }
    if (not $placed) {
        $out[] = $iv;
    }
    return $out;
}
# mergeCover folds intervals into a sorted, disjoint cover (touching bounds merge).
func mergeCover(ivs as list of Interval) {
    def sorted as list of Interval init [];
    for (def iv in $ivs) {
        $sorted = insertByLo($sorted, $iv);
    }
    def merged as list of Interval init [];
    def have as bool init false;
    def cur as Interval;
    def none as list of string init [];
    for (def iv in $sorted) {
        if (not $have) {
            $cur = $iv;
            $have = true;
        } else {
            def c as int init compare($iv.lo, $cur.hi);
            def touch as bool init $c < 0;
            if ($c == 0 and ($cur.hiIncl or $iv.loIncl)) {
                $touch = true;
            }
            if ($touch) {
                def hc as int init compare($iv.hi, $cur.hi);
                if ($hc > 0 or ($hc == 0 and $iv.hiIncl)) {
                    $cur = Interval{
                        lo: $cur.lo,
                        loIncl: $cur.loIncl,
                        hi: $iv.hi,
                        hiIncl: $iv.hiIncl,
                        pins: $none
                    };
                }
            } else {
                $merged[] = $cur;
                $cur = $iv;
            }
        }
    }
    if ($have) {
        $merged[] = $cur;
    }
    return $merged;
}
func coveredByCover(target as Interval, cover as list of Interval) {
    for (def m in $cover) {
        if (loCovers($m, $target) and hiCovers($m, $target)) {
            return true;
        }
    }
    return false;
}

# --- range algebra (exported) --------------------------------------

/**
 * The lowest version that could satisfy a range (its floor), or "" when the
 * range is empty or invalid. Prerelease-precise: `minVersion(">=1.2.3-rc.1")` is
 * "1.2.3-rc.1", `minVersion("^1.2.0")` is "1.2.0", `minVersion(">1.2.3")` is
 * "1.2.4", `minVersion(">1.2.3-rc.1")` is "1.2.3-rc.1.0". Never throws.
 * @param range {string} the range expression
 * @return {string} the lowest satisfying version, or ""
 */
export func minVersion(range as string) as string {
    if (not validRange($range)) {
        return "";
    }
    def ivs as list of Interval init rangeToIntervals($range);
    def have as bool init false;
    def floor as Version;
    for (def iv in $ivs) {
        def cand as Version init $iv.lo;
        def pinned as bool init lists.contains($iv.pins, tupleStr($iv.lo));
        if (len($iv.lo.prerelease) > 0) {
            if (not $pinned) {
                # no prerelease at lo's tuple is in range: its release is next
                $cand = releaseCore($iv.lo);
            } elseif (not $iv.loIncl) {
                # the version right after X.Y.Z-pre is X.Y.Z-pre.0
                $cand = Version{
                    major: $iv.lo.major,
                    minor: $iv.lo.minor,
                    patch: $iv.lo.patch,
                    prerelease: $iv.lo.prerelease + ".0",
                    build: ""
                };
            }
        } elseif (not $iv.loIncl) {
            $cand = nextRelease($iv.lo);
        }
        # Only take a candidate that actually lies within the interval's upper
        # bound: for a release-empty interval (`>1.2.3 <1.2.4`) the bumped patch
        # candidate can overshoot hi, and this interval then contributes no floor.
        def withinHi as bool init not isInf($cand);
        def cmpHi as int init compare($cand, $iv.hi);
        if ($iv.hiIncl) {
            $withinHi = $withinHi and $cmpHi <= 0;
        } else {
            $withinHi = $withinHi and $cmpHi < 0;
        }
        if ($withinHi and (not $have or compare($cand, $floor) < 0)) {
            $floor = $cand;
            $have = true;
        }
    }
    if (not $have) {
        return "";
    }
    return toString($floor);
}

/**
 * Report whether two ranges share at least one satisfying version, prereleases
 * included (a prerelease overlap needs both ranges to pin the same
 * major.minor.patch). `^1.2.0` intersects `>=1.5.0` (true) but not `^2.0.0`.
 * Invalid ranges never intersect.
 * @param rangeA {string} the first range
 * @param rangeB {string} the second range
 * @return {bool} true when the ranges overlap
 */
export func intersects(rangeA as string, rangeB as string) as bool {
    if (not validRange($rangeA) or not validRange($rangeB)) {
        return false;
    }
    def ia as list of Interval init rangeToIntervals($rangeA);
    def ib as list of Interval init rangeToIntervals($rangeB);
    for (def a in $ia) {
        for (def b in $ib) {
            def iv as Interval init intersectIntervals($a, $b);
            if (not intervalEmpty($iv)) {
                if (intervalHasRelease($iv)) {
                    return true;
                }
                # An interval whose only content is prereleases above lo (e.g.
                # `>1.2.3 <1.2.4-rc.5`) pins those at the NEXT tuple, not lo's:
                # `1.2.4-rc.x` has tuple 1.2.4, not 1.2.3. Check both.
                def tLo as string init tupleStr($iv.lo);
                def tNext as string init tupleStr(nextRelease($iv.lo));
                if (lists.contains($a.pins, $tLo) and lists.contains($b.pins, $tLo)) {
                    return true;
                }
                if (lists.contains($a.pins, $tNext) and lists.contains($b.pins, $tNext)) {
                    return true;
                }
            }
        }
    }
    return false;
}

/**
 * Report whether every version allowed by `inner` is also allowed by `outer`
 * (inner is the tighter / implied constraint), prereleases included.
 * `subset("^1.5.0", "^1.0.0")` is true; `subset("^1.0.0", "^1.5.0")` is false.
 * @param inner {string} the candidate subset range
 * @param outer {string} the superset range
 * @return {bool} true when inner is a subset of outer
 */
export func subset(inner as string, outer as string) as bool {
    if (not validRange($inner) or not validRange($outer)) {
        return false;
    }
    def innerIvs as list of Interval init rangeToIntervals($inner);
    if (len($innerIvs) == 0) {
        return true;
    }
    def outerIvs as list of Interval init rangeToIntervals($outer);
    def cover as list of Interval init mergeCover($outerIvs);
    def none as list of string init [];
    for (def s in $innerIvs) {
        if (not coveredByCover($s, $cover)) {
            return false;
        }
        for (def t in $s.pins) {
            def tcover as list of Interval init [];
            for (def o in $outerIvs) {
                if (lists.contains($o.pins, $t)) {
                    $tcover[] = $o;
                }
            }
            def preSpan as Interval init Interval{
                lo: preMin($t),
                loIncl: true,
                hi: releaseCore(parse($t)),
                hiIncl: false,
                pins: $none
            };
            def sPre as Interval init intersectIntervals($s, $preSpan);
            if (not intervalEmpty($sPre)) {
                if (not coveredByCover($sPre, mergeCover($tcover))) {
                    return false;
                }
            }
        }
    }
    return true;
}

/**
 * Report whether a version is greater than every version a range allows (beyond
 * its upper extreme). False for an unbounded range or a version in an interior
 * gap.
 * @param version {string} the version to test
 * @param range {string} the range expression
 * @return {bool} true when version is above the whole range
 */
export func gtr(version as string, range as string) as bool {
    if (not isValid($version) or not validRange($range)) {
        return false;
    }
    def ivs as list of Interval init rangeToIntervals($range);
    if (len($ivs) == 0) {
        return false;
    }
    def maxHi as Version init floorVersion();
    def maxIncl as bool init false;
    for (def iv in $ivs) {
        def c as int init compare($iv.hi, $maxHi);
        if ($c > 0) {
            $maxHi = $iv.hi;
            $maxIncl = $iv.hiIncl;
        } elseif ($c == 0) {
            $maxIncl = $maxIncl or $iv.hiIncl;
        }
    }
    if (isInf($maxHi)) {
        return false;
    }
    def c as int init compare(parse($version), $maxHi);
    return $c > 0 or ($c == 0 and not $maxIncl);
}

/**
 * Report whether a version is less than every version a range allows (below its
 * lower extreme).
 * @param version {string} the version to test
 * @param range {string} the range expression
 * @return {bool} true when version is below the whole range
 */
export func ltr(version as string, range as string) as bool {
    if (not isValid($version) or not validRange($range)) {
        return false;
    }
    def ivs as list of Interval init rangeToIntervals($range);
    if (len($ivs) == 0) {
        return false;
    }
    def minLo as Version init infVersion();
    def minIncl as bool init false;
    for (def iv in $ivs) {
        def c as int init compare($iv.lo, $minLo);
        if ($c < 0) {
            $minLo = $iv.lo;
            $minIncl = $iv.loIncl;
        } elseif ($c == 0) {
            $minIncl = $minIncl or $iv.loIncl;
        }
    }
    def c as int init compare(parse($version), $minLo);
    return $c < 0 or ($c == 0 and not $minIncl);
}

/**
 * Report whether a version is beyond a range's extremes (above it or below it).
 * A version in an interior gap of a multi-clause range is not "outside".
 * @param version {string} the version to test
 * @param range {string} the range expression
 * @return {bool} true when version is above or below the whole range
 */
export func outside(version as string, range as string) as bool {
    return gtr($version, $range) or ltr($version, $range);
}

/**
 * Simplify a range against a known list of versions: return the shortest range
 * that matches exactly the same subset of `versions`. Runs of consecutive
 * matching versions collapse to `>=lo <=hi` clauses joined by `||`; the original
 * range is kept when it is already at least as short. "*" when every listed
 * version matches, `<0.0.0-0` (matches nothing) when none do.
 * @param versions {list of string} the known versions
 * @param range {string} the range to simplify
 * @return {string} the simplified range
 * @throws {Error} kind "value" when the range is not valid
 */
export func simplifyRange(versions as list of string, range as string) as string {
    checkRange($range);
    def ivs as list of Interval init rangeToIntervals($range);
    def all as list of Version init [];
    for (def v in $versions) {
        if (isValid($v)) {
            $all[] = parse($v);
        }
    }
    def sorted as list of Version init sort($all);
    def clauses as list of string init [];
    def matched as int init 0;
    def anyPre as bool init false;
    def i as int init 0;
    def n as int init len($sorted);
    while ($i < $n) {
        if (satisfiesVer($sorted[$i], $ivs)) {
            def startS as string init toString($sorted[$i]);
            def endS as string init $startS;
            $matched = $matched + 1;
            if (isPrerelease($sorted[$i])) {
                $anyPre = true;
            }
            while ($i + 1 < $n and satisfiesVer($sorted[$i + 1], $ivs)) {
                $i = $i + 1;
                $endS = toString($sorted[$i]);
                $matched = $matched + 1;
                if (isPrerelease($sorted[$i])) {
                    $anyPre = true;
                }
            }
            if ($startS == $endS) {
                $clauses[] = $startS;
            } else {
                $clauses[] = ">=" + $startS + " <=" + $endS;
            }
        }
        $i = $i + 1;
    }
    if ($matched == 0) {
        return "<0.0.0-0";
    }
    # Pick a candidate simplification, but never take the "*" shortcut when a
    # prerelease matched: "*" excludes prereleases, so it would drop them.
    def candidate as string init "";
    if ($matched == $n and len($clauses) == 1 and not $anyPre) {
        $candidate = "*";
    } else {
        def joined as string init strings.join($clauses, " || ");
        def orig as string init strings.trim($range);
        if (len($orig) <= len($joined)) {
            $candidate = $orig;
        } else {
            $candidate = $joined;
        }
    }
    # Verify the candidate selects exactly the versions the original range did;
    # otherwise fall back to an explicit OR of the matched versions (which
    # always reproduces the set exactly, prereleases included).
    if (sameMatchSet($sorted, rangeToIntervals($candidate), $ivs)) {
        return $candidate;
    }
    def pins as list of string init [];
    for (def v in $sorted) {
        if (satisfiesVer($v, $ivs)) {
            $pins[] = toString($v);
        }
    }
    return strings.join($pins, " || ");
}

# sameMatchSet reports whether `candidate` and `orig` accept exactly the same
# subset of `sorted`.
func sameMatchSet(
    sorted as list of Version,
    candidate as list of Interval,
    orig as list of Interval) {
    for (def v in $sorted) {
        if (not (satisfiesVer($v, $candidate) == satisfiesVer($v, $orig))) {
            return false;
        }
    }
    return true;
}
