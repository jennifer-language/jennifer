# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# White-box tests for modules/validate.j. Run: jennifer test modules/validate_test.j
#
# The overlay splices validate.j in front of this file, so the tests reach both
# its exported surface (required / check / ok / ...) and its private helpers
# (applyRule, parsesInt, isEmail, alwaysTrue, ...) by bare identifier.

use testing;

# A predicate for the custom rule.
func even(v as string) {
    return convert.toInt($v) % 2 == 0;
}

func firstMsg(errs as list of Failure, field as string) {
    for (def e in $errs) {
        if ($e.field == $field) {
            return $e.message;
        }
    }
    return "";
}

func paramOf(errs as list of Failure, field as string) {
    for (def e in $errs) {
        if ($e.field == $field) {
            return $e.param;
        }
    }
    return "";
}

# --- rule builders set the right shape ---

func testRuleBuilders() {
    testing.assertEqual(required().kind, "required");
    testing.assertEqual(integer().kind, "integer");
    testing.assertEqual(number().kind, "number");
    testing.assertEqual(boolean().kind, "boolean");
    testing.assertEqual(min(1.5).num, 1.5);
    testing.assertEqual(max(9.0).num, 9.0);
    testing.assertEqual(minLen(3).intVal, 3);
    testing.assertEqual(maxLen(8).intVal, 8);
    testing.assertEqual(pattern("^x$").str, "^x$");
    testing.assertEqual(email().kind, "email");
    testing.assertEqual(url().kind, "url");
    testing.assertEqual(datetime("%Y-%m-%d").str, "%Y-%m-%d");
    testing.assertEqual(len(oneOf(["a", "b"]).choices), 2);
    testing.assertEqual(len(noneOf(["a", "b"]).choices), 2);
    def base as pw.Schema;
    testing.assertEqual(password($base).kind, "password");
    testing.assertEqual(custom(even, "must be even").message, "must be even");
    testing.assertEqual(withMessage(email(), "bad").message, "bad");
}

# --- a fully valid payload has no failures ---

func testAllValid() {
    def rules as map of string to list of Rule init {
        "email": [required(), email()],
        "age": [required(), integer(), min(0.0), max(150.0)],
        "name": [required(), minLen(2), maxLen(10)],
        "role": [oneOf(["admin", "user"])],
        "site": [url()],
        "flag": [boolean()],
        "score": [number()],
        "even": [custom(even, "must be even")]
    };
    def data as map of string to string init {
        "email": "a@b.com",
        "age": "30",
        "name": "Ada",
        "role": "admin",
        "site": "https://example.com",
        "flag": "true",
        "score": "1.5",
        "even": "4"
    };
    testing.assertTrue(ok($data, $rules));
    testing.assertEqual(len(check($data, $rules)), 0);
}

# --- each rule fails with the right message ---

func testEachRuleFails() {
    def rules as map of string to list of Rule init {
        "email": [email()],
        "site": [url()],
        "n": [integer()],
        "f": [number()],
        "b": [boolean()],
        "lo": [min(10.0)],
        "hi": [max(5.0)],
        "short": [minLen(3)],
        "long": [maxLen(2)],
        "pat": [pattern("^[0-9]+$")],
        "role": [oneOf(["admin", "user"])],
        "even": [custom(even, "must be even")]
    };
    def data as map of string to string init {
        "email": "nope",
        "site": "xx",
        "n": "x",
        "f": "x",
        "b": "maybe",
        "lo": "3",
        "hi": "9",
        "short": "ab",
        "long": "abc",
        "pat": "abc",
        "role": "root",
        "even": "3"
    };
    def errs as list of Failure init check($data, $rules);
    testing.assertEqual(len($errs), 12);
    testing.assertEqual(firstMsg($errs, "email"), "must be a valid email address");
    testing.assertEqual(firstMsg($errs, "site"), "must be a valid URL");
    testing.assertEqual(firstMsg($errs, "n"), "must be an integer");
    testing.assertEqual(firstMsg($errs, "f"), "must be a number");
    testing.assertEqual(firstMsg($errs, "b"), "must be true or false");
    testing.assertEqual(firstMsg($errs, "lo"), "must be at least 10.0");
    testing.assertEqual(firstMsg($errs, "hi"), "must be at most 5.0");
    testing.assertEqual(firstMsg($errs, "short"), "must be at least 3 characters");
    testing.assertEqual(firstMsg($errs, "long"), "must be at most 2 characters");
    testing.assertEqual(firstMsg($errs, "pat"), "is not in the expected format");
    testing.assertEqual(firstMsg($errs, "role"), "must be one of: admin, user");
    testing.assertEqual(firstMsg($errs, "even"), "must be even");
}

# --- required / optional-blank semantics ---

func testRequiredAbsentAndBlank() {
    def rules as map of string to list of Rule init {"x": [required(), minLen(2)]};
    # absent -> required fires
    testing.assertEqual(len(check({}, $rules)), 1);
    # present but blank -> required fires (and minLen is skipped for blank)
    def blank as map of string to string init {"x": ""};
    def eb as list of Failure init check($blank, $rules);
    testing.assertEqual(len($eb), 1);
    testing.assertEqual($eb[0].rule, "required");
}

func testOptionalBlankPasses() {
    # no `required`: an absent or blank field passes every rule
    def rules as map of string to list of Rule init {"x": [integer(), min(0.0), email()]};
    testing.assertTrue(ok({}, $rules));
    def blank as map of string to string init {"x": ""};
    testing.assertTrue(ok($blank, $rules));
}

# --- min/max on a non-numeric value reports "must be a number" ---

func testMinMaxNonNumeric() {
    def rules as map of string to list of Rule init {"a": [min(0.0)], "b": [max(0.0)]};
    def data as map of string to string init {"a": "x", "b": "y"};
    def errs as list of Failure init check($data, $rules);
    testing.assertEqual(len($errs), 2);
    testing.assertEqual(firstMsg($errs, "a"), "must be a number");
    testing.assertEqual(firstMsg($errs, "b"), "must be a number");
}

func testMinMaxBoundariesPass() {
    def rules as map of string to list of Rule init {"a": [min(5.0), max(5.0)]};
    testing.assertTrue(ok({"a": "5"}, $rules)); # equal passes both
    testing.assertFalse(ok({"a": "4"}, $rules)); # below min
    testing.assertFalse(ok({"a": "6"}, $rules)); # above max
}

# --- custom pass + a per-rule message override ---

func testCustomAndOverride() {
    def rules as map of string to list of Rule init {"n": [custom(even, "must be even")]};
    testing.assertTrue(ok({"n": "8"}, $rules));
    testing.assertFalse(ok({"n": "7"}, $rules));
    # withMessage overrides the default on any rule
    def r2 as map of string to list of Rule init {"e": [withMessage(email(), "enter an email")]};
    testing.assertEqual(firstMsg(check({"e": "nope"}, $r2), "e"), "enter an email");
}

# --- messages / byField renderers ---

func testMessagesAndByField() {
    def rules as map of string to list of Rule init {"x": [required(), minLen(3)]};
    def errs as list of Failure init check({"x": ""}, $rules);
    def m as list of string init messages($errs);
    testing.assertEqual($m[0], "x: is required");

    # byField groups; a field with two failures collects both
    def two as map of string to list of Rule init {"p": [minLen(5), pattern("^[0-9]+$")]};
    def be as list of Failure init check({"p": "ab"}, $two);
    def bf as map of string to list of string init byField($be);
    testing.assertEqual(len($bf["p"]), 2);
}

# --- date rule (format + calendar validity via time.parse) ---

func testDatetimeRule() {
    def rules as map of string to list of Rule init {"dob": [datetime("%d.%m.%Y")]};
    testing.assertTrue(ok({"dob": "25.12.2026"}, $rules)); # valid
    testing.assertFalse(ok({"dob": "2026-12-25"}, $rules)); # wrong format
    testing.assertFalse(ok({"dob": "25.13.2026"}, $rules)); # month 13 (calendar-invalid)
    testing.assertEqual(
        firstMsg(check({"dob": "nope"}, $rules), "dob"),
        "must be a valid date/time");
    # ISO + a friendly override
    testing.assertTrue(ok({"d": "2026-01-31"}, {"d": [datetime("%Y-%m-%d")]}));
}

# --- a custom predicate's own throw is a failure; others are passed on ---

# evenStrict rejects a non-numeric value by throwing a kind of its own.
func evenStrict(v as string) {
    if (not regex.matches('^-?[0-9]+$', $v)) {
        throw Error{kind: "parity", message: "not a number"};
    }
    return convert.toInt($v) % 2 == 0;
}

func testCustomPredicateThrowIsCaught() {
    # A throw of the predicate's own kind marks the value invalid (a failure)
    # rather than escaping check.
    def rules as map of string to list of Rule init {"n": [custom(evenStrict, "must be even")]};
    def errs as list of Failure init check({"n": "abc"}, $rules);
    testing.assertEqual(len($errs), 1);
    testing.assertEqual($errs[0].message, "must be even");
    testing.assertTrue(ok({"n": "4"}, $rules));
    # A library's data error (convert.toInt on "abc": kind "convert") is the
    # value's fault too.
    def naive as map of string to list of Rule init {"n": [custom(even, "must be even")]};
    testing.assertEqual(len(check({"n": "abc"}, $naive)), 1);
    testing.assertTrue(ok({"n": "4"}, $naive));
}

# outOfRange is a predicate with a bug: an index past the end (kind "runtime").
func outOfRange(v as string) {
    def xs as list of int init [];
    return $xs[len($v)] == 0;
}

func capped(v as string) {
    throw Error{kind: "limit", message: "lookup cap reached"};
}
func twoArgs(v as string, w as string) {
    return true;
}
func notBool(v as string) {
    return 1;
}
func checkCustom(fn as func) {
    return check({"n": "abc"}, {"n": [custom($fn, "bad")]});
}
func checkCapped() {
    return checkCustom(capped);
}
func checkOutOfRange() {
    return checkCustom(outOfRange);
}
func checkTwoArgs() {
    return checkCustom(twoArgs);
}
func checkNotBool() {
    return checkCustom(notBool);
}

# A generic kind reports the situation, not the value, and kind "runtime" or a
# non-bool result is the predicate's bug: none of them may read as "invalid".
func testCustomPredicatePassesOnOtherErrors() {
    testing.assertThrows("checkCapped", "limit");
    testing.assertThrows("checkOutOfRange", "runtime");
    testing.assertThrows("checkTwoArgs", "runtime");
    testing.assertThrows("checkNotBool", "value");
}

# A URL must hold a well-formed authority (uri.parse throws, which url() reads
# as a failure) and only well-formed percent escapes.
func testUrlRejectsMalformedAuthorityAndEscapes() {
    for (def bad in [
        "http://[::1]junk/",
        "http://[::1]x:99999/",
        "http://a:b:c/",
        "http://a:-5/",
        "http://a/%zz",
        "http://a/%4",
        "http://a/x%"
    ]) {
        testing.assertEqual(len(checkValue("u", $bad, [url()])), 1);
    }
    for (def good in ["http://[::1]:8080/x", "http://a/%4F%4f", "https://example.com/?q=a%20b"]) {
        testing.assertEqual(len(checkValue("u", $good, [url()])), 0);
    }
}

# --- Failure.param + localize (i18n / custom messages) ---

func testParamAndLocalize() {
    def rules as map of string to list of Rule init {
        "a": [min(5.0)],
        "b": [minLen(3)],
        "c": [oneOf(["x", "y"])],
        "d": [datetime("%Y")],
        "e": [email()]
    };
    def data as map of string to string init {
        "a": "1",
        "b": "x",
        "c": "q",
        "d": "nope",
        "e": "bad"
    };
    def errs as list of Failure init check($data, $rules);
    # param carries the rule's argument; parameterless rules (email) -> ""
    testing.assertEqual(paramOf($errs, "a"), "5.0");
    testing.assertEqual(paramOf($errs, "b"), "3");
    testing.assertEqual(paramOf($errs, "c"), "x, y");
    testing.assertEqual(paramOf($errs, "d"), "%Y");
    testing.assertEqual(paramOf($errs, "e"), "");
    # localize: %param% / %field% substitution; unlisted rules keep the default.
    # The markers are brace-free, so they never collide with string interpolation.
    def tmpl as map of string to string init {
        "min": "at least %param%!",
        "oneOf": "%field%: pick %param%"
    };
    def loc as list of Failure init localize($errs, $tmpl);
    testing.assertEqual(firstMsg($loc, "a"), "at least 5.0!");
    testing.assertEqual(firstMsg($loc, "c"), "c: pick x, y");
    testing.assertEqual(firstMsg($loc, "e"), "must be a valid email address");
}

# --- noneOf (blacklist) ---

func testNoneOf() {
    def rules as map of string to list of Rule init {
        "u": [noneOf(["admin", "root", "Administrator"])]
    };
    testing.assertTrue(ok({"u": "bob"}, $rules)); # not blocked
    testing.assertFalse(ok({"u": "root"}, $rules)); # blocked
    testing.assertTrue(ok({"u": "Root"}, $rules)); # case-sensitive: "Root" != "root"
    testing.assertEqual(
        firstMsg(check({"u": "admin"}, $rules), "u"),
        "must not be one of: admin, root, Administrator");
    testing.assertEqual(paramOf(check({"u": "admin"}, $rules), "u"), "admin, root, Administrator");
    testing.assertTrue(ok({}, $rules)); # absent -> only required fires
}

# --- password (passthrough to the password module's policy engine) ---

func testPasswordRule() {
    def base as pw.Schema;
    def policy as pw.Schema init pw.withMinimums(pw.withLength($base, 8, 64), 1, 1, 1, 0);
    def rules as map of string to list of Rule init {"pw": [required(), password($policy)]};
    testing.assertTrue(ok({"pw": "Str0ngPass"}, $rules)); # 10 chars, upper+lower+digit
    # too short + missing classes -> one failure carrying the policy's joined reasons
    def errs as list of Failure init check({"pw": "weak"}, $rules);
    testing.assertEqual(len($errs), 1);
    testing.assertEqual($errs[0].rule, "password");
    testing.assertTrue(strings.contains($errs[0].message, "too short"));
    # withMessage collapses the policy reasons to a single hint
    def r2 as map of string to list of Rule init {
        "pw": [withMessage(password($policy), "8+ chars, mixed case + a digit")]
    };
    testing.assertEqual(
        firstMsg(check({"pw": "weak"}, $r2), "pw"),
        "8+ chars, mixed case + a digit");
    # absent/blank is skipped (pair with required to demand a value)
    testing.assertTrue(ok({}, {"pw": [password($policy)]}));
    testing.assertTrue(ok({"pw": ""}, {"pw": [password($policy)]}));
}

# --- localize escaping (%%) + single-pass (no re-scan) ---

func testLocalizeEscaping() {
    def rules as map of string to list of Rule init {"x": [min(5.0)]};
    def errs as list of Failure init check({"x": "1"}, $rules);
    # %% -> literal %, in a cooked string (the string engine never touches %)
    testing.assertEqual(
        firstMsg(localize($errs, {"min": "at least %param% (100%% sure)"}), "x"),
        "at least 5.0 (100% sure)");
    # identical result from a raw-string template - %% is the module's escape, not the engine's
    testing.assertEqual(
        firstMsg(localize($errs, {"min": 'at least %param% (100%% sure)'}), "x"),
        "at least 5.0 (100% sure)");
    # single pass: a param value that itself contains "%field%" is NOT re-scanned
    def rr as map of string to list of Rule init {"fld": [oneOf(["%field%"])]};
    def er as list of Failure init check({"fld": "nope"}, $rr);
    testing.assertEqual(firstMsg(localize($er, {"oneOf": "pick %param%"}), "fld"), "pick %field%");
    # applyTemplate directly
    testing.assertEqual(applyTemplate("%field%: %param%", "P", "F"), "F: P");
    testing.assertEqual(applyTemplate("100%% %bogus%", "P", "F"), "100% %bogus%");
    testing.assertEqual(applyTemplate("ä %para", "P", "F"), "ä %para");
    testing.assertEqual(applyTemplate("%", "P", "F"), "%");
    testing.assertEqual(applyTemplate("", "P", "F"), "");
    testing.assertEqual(applyTemplate("%param%%field%%%", "%field%", "F"), "%field%F%");
}

# --- private helpers directly ---

func testHelpers() {
    testing.assertTrue(alwaysTrue("anything"));
    testing.assertTrue(parsesInt("42"));
    testing.assertFalse(parsesInt("4.2"));
    testing.assertTrue(parsesFloat("4.2"));
    testing.assertFalse(parsesFloat("x"));
    testing.assertTrue(isEmail("a@b.co"));
    testing.assertFalse(isEmail("a@b"));
    testing.assertTrue(isUrl("http://h/p"));
    testing.assertFalse(isUrl("relative/path"));
    testing.assertEqual(msgOr(required(), "def"), "def");
    testing.assertEqual(msgOr(withMessage(required(), "over"), "def"), "over");
}

# --- one value, and the throwing forms ---

func testCheckValue() {
    def errs as list of Failure init checkValue("age", "x", [integer(), min(0.0)]);
    testing.assertEqual(len($errs), 2);
    testing.assertEqual($errs[0].field, "age");
    testing.assertEqual($errs[0].rule, "integer");
    testing.assertEqual(len(checkValue("age", "42", [integer(), min(0.0)])), 0);
    # blank passes all but required, as in check
    testing.assertEqual(len(checkValue("sku", "", [pattern("^[A-Z]+$")])), 0);
    def eb as list of Failure init checkValue("sku", "", [required(), pattern("^[A-Z]+$")]);
    testing.assertEqual(len($eb), 1);
    testing.assertEqual($eb[0].rule, "required");
    testing.assertEqual(len(checkValue("any", "v", [])), 0);
}

func testEnsureValue() {
    ensureValue("email", "a@b.co", [required(), email()]);
    def caught as bool init false;
    try {
        ensureValue(
            "percent",
            "141",
            [integer(), max(100.0), withMessage(custom(even, ""), "must be even")]);
    } catch (e) {
        $caught = true;
        testing.assertEqual($e.kind, ERROR_KIND);
        testing.assertEqual(
            $e.message,
            "validation: percent: must be at most 100.0; percent: must be even");
    }
    testing.assertTrue($caught);
}

func testEnsure() {
    def rules as map of string to list of Rule init {"name": [required()], "age": [integer()]};
    ensure({"name": "Ada", "age": "36"}, $rules);
    def caught as bool init false;
    try {
        ensure({"age": "old"}, $rules);
    } catch (e) {
        $caught = true;
        testing.assertEqual($e.kind, "validation");
        testing.assertTrue(strings.contains($e.message, "name: is required"));
        testing.assertTrue(strings.contains($e.message, "age: must be an integer"));
    }
    testing.assertTrue($caught);
}

# --- url / email shape, and a bad pattern ---

func testUrlShape() {
    for (def good in [
        "https://example.com",
        "http://h:8080/p?q=1#f",
        "http://[::1]:80/x",
        "ftp://user@h.de/",
        "http://192.0.2.1/",
        "urn+x://h"
    ]) {
        testing.assertTrue(isUrl($good));
    }
    for (def bad in [
        "http://[::1",
        "http://exa mple.com",
        "http://h\tx/",
        "http:///x",
        "http://h:99999/",
        "http://h:8a/",
        "1http://h",
        "relative/path",
        "http://h/a b",
        "http://h/\n",
        "http://h/a\u00a0b",
        "http://h/a\u2028b",
        "http://h/\u3000",
        "http://h/a\u202eb",
        "http://h\u200e/",
        "\ufeffhttp://h/"
    ]) {
        testing.assertFalse(isUrl($bad));
    }
}

func testEmailShape() {
    testing.assertTrue(isEmail("ä@ö.de"));
    testing.assertFalse(isEmail("a\u0001b@c.de"));
    testing.assertFalse(isEmail("a@c.de\u007f"));
    # Unicode whitespace, which RE2's \s does not cover
    testing.assertFalse(isEmail("a\u00a0b@c.de"));
    testing.assertFalse(isEmail("a@c\u2028.de"));
    testing.assertFalse(isEmail("a@c.de\u3000"));
    # Unicode format characters: bidi override / mark, BOM, zero-width space
    testing.assertFalse(isEmail("a\u202eb@c.de"));
    testing.assertFalse(isEmail("a@c\u200e.de"));
    testing.assertFalse(isEmail("\ufeffa@c.de"));
    testing.assertFalse(isEmail("a@c.d\u200be"));
}

func testBadPatternFailsWhenBuilt() {
    testing.assertThrows("badPattern", "runtime");
}

func badPattern() {
    pattern("(");
}

# Only RFC 3986 characters, one "@" in the authority, one "#", and a valid IPv6
# literal.
func testUrlRefusesOtherCharactersAndBadLiterals() {
    for (def bad in [
        "http://[:::::]/",
        "http://[1:2:3]/",
        "http://a@b@c/",
        'http://h/a\b',
        'http://h/"x"',
        "http://h/<b>",
        "http://h/a|b",
        "http://h/`",
        'http://h/{x}',
        "http://h/^",
        "http://h/#a#b",
        "http://h/\u00e4"
    ]) {
        testing.assertFalse(isUrl($bad));
    }
    for (def good in [
        "http://[2001:db8::1]/x",
        "http://[::ffff:1.2.3.4]/",
        "http://u:p@h/",
        "http://h/a@b?x[]=1&y='(z)'*;,+$!~#f/?",
        "http://h/%C3%A4"
    ]) {
        testing.assertTrue(isUrl($good));
    }
}

func unknownKind() {
    ok({"a": "x"}, {"a": [baseRule("integr")]});
}
func unknownKindBlank() {
    ok({}, {"a": [baseRule("")]});
}

# Every builder's kind is known; any other is an error, on a blank value too.
func testUnknownRuleKindThrows() {
    def anySchema as pw.Schema;
    testing.assertThrows("unknownKind", "value");
    testing.assertThrows("unknownKindBlank", "value");
    def none as list of string init [];
    for (def r in [
        required(),
        integer(),
        number(),
        boolean(),
        min(1.0),
        max(1.0),
        minLen(1),
        maxLen(1),
        pattern("x"),
        email(),
        url(),
        oneOf($none),
        noneOf($none),
        password($anySchema),
        datetime("%Y"),
        custom(alwaysTrue, "m")
    ]) {
        testing.assertTrue(lists.contains(RULE_KINDS, $r.kind));
    }
}
