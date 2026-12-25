# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# White-box tests for modules/args.j. Run: jennifer test modules/args_test.j
#
# The overlay splices args.j in front of this file, so the tests reach both its
# exported surface (parser / flag / parse / asString / ...) and its private
# helpers (findLong, validateValue, isIntStr, isShortFlag, ...) by bare
# identifier.

use testing;
use time;

# A parser exercising most argument kinds, reused across tests.
func demo() {
    def p as Parser init parser("demo", "a demo tool");
    $p = flag($p, "name", "n", "world", "who");
    $p = intFlag($p, "count", "c", 1, "how many");
    $p = floatFlag($p, "scale", "s", 1.5, "scale factor");
    $p = boolFlag($p, "loud", "l", "shout");
    $p = countFlag($p, "verbose", "v", "verbosity");
    $p = listFlag($p, "define", "D", "defines");
    $p = flag($p, "mode", "m", "debug", "build mode");
    $p = choices($p, ["debug", "release"]);
    return $p;
}

# --- flags: values, shorts, bundling, count, append ---

func testLongAndShortValues() {
    def r as Result init parse(demo(), ["prog", "--name", "Ada", "-c", "3"]);
    testing.assertEqual(asString($r, "name"), "Ada");
    testing.assertEqual(asInt($r, "count"), 3);
    testing.assertTrue(has($r, "name"));
}

func testInlineEquals() {
    def r as Result init parse(demo(), ["prog", "--name=Bo", "--count=7"]);
    testing.assertEqual(asString($r, "name"), "Bo");
    testing.assertEqual(asInt($r, "count"), 7);
}

func testShortBundlingCountAndBool() {
    def r as Result init parse(demo(), ["prog", "-lvv"]);
    testing.assertTrue(asBool($r, "loud"));
    testing.assertEqual(count($r, "verbose"), 2);
}

func testShortValueGlued() {
    def r as Result init parse(demo(), ["prog", "-nAda"]); # -n glued value
    testing.assertEqual(asString($r, "name"), "Ada");
}

func testLongCountAndBool() {
    def r as Result init parse(demo(), ["prog", "--verbose", "--verbose", "--loud"]);
    testing.assertEqual(count($r, "verbose"), 2);
    testing.assertTrue(asBool($r, "loud"));
}

func testUsageShowsRequired() {
    def p as Parser init required(flag(parser("t", ""), "key", "k", "", "the key"));
    testing.assertContains(usage($p), "(required)");
}

func testFloatFlag() {
    def r as Result init parse(demo(), ["prog", "-s", "2.5"]);
    testing.assertEqual(asFloat($r, "scale"), 2.5);
}

func testAppendList() {
    def r as Result init parse(demo(), ["prog", "-D", "A=1", "--define=B=2"]);
    def d as list of string init asList($r, "define");
    testing.assertEqual(len($d), 2);
    testing.assertEqual($d[0], "A=1");
    testing.assertEqual($d[1], "B=2");
}

func testDefaultsApplied() {
    def r as Result init parse(demo(), ["prog"]);
    testing.assertEqual(asString($r, "name"), "world");
    testing.assertEqual(asInt($r, "count"), 1);
    testing.assertEqual(asFloat($r, "scale"), 1.5);
    testing.assertFalse(asBool($r, "loud"));
    testing.assertEqual(count($r, "verbose"), 0);
    testing.assertEqual(len(asList($r, "define")), 0);
    testing.assertFalse(has($r, "name"));
}

func testEndOfFlagsMarker() {
    def p as Parser init positional(parser("t", ""), "x", "");
    def r as Result init parse($p, ["prog", "--", "--looks-like-flag"]);
    testing.assertEqual(asString($r, "x"), "--looks-like-flag");
}

func testNegativeNumberPositional() {
    def p as Parser init positional(parser("t", ""), "x", "");
    def r as Result init parse($p, ["prog", "-5"]);
    testing.assertEqual(asString($r, "x"), "-5");
}

# --- positionals + nargs ---

func testSinglePositional() {
    def p as Parser init positional(parser("t", ""), "target", "");
    def r as Result init parse($p, ["prog", "app"]);
    testing.assertEqual(asString($r, "target"), "app");
}

func testOptionalPositional() {
    def p as Parser init positionalOpt(parser("t", ""), "target", "auto", "");
    testing.assertEqual(asString(parse($p, ["prog"]), "target"), "auto");
    testing.assertEqual(asString(parse($p, ["prog", "x"]), "target"), "x");
}

func testVariadicStar() {
    def p as Parser init positionalList(parser("t", ""), "files", "");
    testing.assertEqual(len(asList(parse($p, ["prog"]), "files")), 0);
    testing.assertEqual(len(asList(parse($p, ["prog", "a", "b", "c"]), "files")), 3);
}

func testVariadicPlus() {
    def p as Parser init positionalList1(parser("t", ""), "files", "");
    testing.assertEqual(len(asList(parse($p, ["prog", "a"]), "files")), 1);
}

func testExactN() {
    def p as Parser init positionalN(parser("t", ""), "pair", 2, "");
    def r as Result init parse($p, ["prog", "a", "b"]);
    testing.assertEqual(len(asList($r, "pair")), 2);
    testing.assertTrue(has($r, "pair"));
}

func testMixedFlagAndPositionals() {
    def p as Parser init parser("t", "");
    $p = boolFlag($p, "v", "v", "");
    $p = positional($p, "cmd", "");
    $p = positionalList($p, "rest", "");
    def r as Result init parse($p, ["prog", "-v", "run", "a", "b"]);
    testing.assertTrue(asBool($r, "v"));
    testing.assertEqual(asString($r, "cmd"), "run");
    testing.assertEqual(len(asList($r, "rest")), 2);
}

# --- required + choices ---

func testRequiredFlagSupplied() {
    def p as Parser init required(flag(parser("t", ""), "key", "k", "", ""));
    testing.assertEqual(asString(parse($p, ["prog", "--key", "v"]), "key"), "v");
}

func testChoicesAccepted() {
    def r as Result init parse(demo(), ["prog", "-m", "release"]);
    testing.assertEqual(asString($r, "mode"), "release");
}

# --- subcommands ---

func testSubcommand() {
    def sub as Parser init positional(parser("add", "add"), "url", "");
    def top as Parser init command(
        boolFlag(parser("git", ""), "quiet", "q", ""),
        "add",
        "add a remote",
        $sub);
    def r as Result init parse($top, ["prog", "-q", "add", "http://x"]);
    testing.assertEqual($r.command, "add");
    testing.assertEqual(asString($r, "url"), "http://x");
    testing.assertTrue(asBool($r, "quiet"));
}

# Nested subcommands: `command` is the outermost word, `commands` the whole
# path, and each level's arguments land in the one Result.
func testNestedSubcommandPath() {
    def add as Parser init positional(parser("tool user add", ""), "name", "");
    def user as Parser init command(parser("tool user", ""), "add", "add a user", $add);
    $user = command($user, "list", "list users", parser("tool user list", ""));
    def top as Parser init command(parser("tool", ""), "user", "users", $user);
    $top = command($top, "version", "print the version", parser("tool version", ""));
    def r as Result init parse($top, ["tool", "user", "add", "ada"]);
    testing.assertEqual($r.command, "user");
    testing.assertEqual($r.commands, ["user", "add"]);
    testing.assertEqual(asString($r, "name"), "ada");
    testing.assertEqual(parse($top, ["tool", "version"]).commands, ["version"]);
    testing.assertEqual(parse($top, ["tool"]).commands, []);
    def h as map of string to func init {
        "user add": func(got as Result) as string {
            return "add " + asString($got, "name");
        },
        "user": func(got as Result) as string {
            return "user " + $got.commands[1];
        },
        "version": func(got as Result) as string {
            return "0";
        }
    };
    testing.assertEqual(dispatch($r, $h), "add ada");
    testing.assertEqual(dispatch(parse($top, ["tool", "user", "list"]), $h), "user list");
    testing.assertEqual(dispatch(parse($top, ["tool", "version"]), $h), "0");
}

# The parent's flags keep their defaults and required checks when a subcommand
# runs.
func testSubcommandFinalizesParentFlags() {
    def sub as Parser init positional(parser("add", "add"), "url", "");
    def top as Parser init flag(parser("git", ""), "color", "c", "auto", "");
    $top = command($top, "add", "add a remote", $sub);
    def r as Result init parse($top, ["prog", "add", "http://x"]);
    testing.assertEqual(asString($r, "color"), "auto");
    testing.assertFalse(has($r, "color"));
}

# --flag=true / --flag=false set a bool flag explicitly.
func testBoolInlineValue() {
    def p as Parser init boolFlag(parser("t", ""), "verbose", "v", "");
    testing.assertFalse(asBool(parse($p, ["prog", "--verbose=false"]), "verbose"));
    testing.assertTrue(asBool(parse($p, ["prog", "--verbose=true"]), "verbose"));
    testing.assertTrue(asBool(parse($p, ["prog", "--verbose"]), "verbose"));
}

# --- help / version ---

func testHelpLong() {
    def r as Result init parse(demo(), ["prog", "--help"]);
    testing.assertTrue($r.done);
    testing.assertContains($r.helpText, "Usage: demo");
}

func testHelpShort() {
    def r as Result init parse(demo(), ["prog", "-h"]);
    testing.assertTrue($r.done);
}

func testVersion() {
    def p as Parser init version(parser("t", ""), "1.2.3");
    def r as Result init parse($p, ["prog", "--version"]);
    testing.assertTrue($r.done);
    testing.assertEqual($r.helpText, "1.2.3");
}

func testUsageContent() {
    def sub as Parser init parser("go", "run it");
    def p as Parser init positional(demo(), "target", "the target");
    $p = version($p, "9");
    # no builder makes a parser with both; usage prints each list it finds
    $p.commands[] = Command{name: "go", help: "run it", parser: $sub};
    def u as string init usage($p);
    testing.assertContains($u, "Options:");
    testing.assertContains($u, "--name");
    testing.assertContains($u, "one of: debug, release");
    testing.assertContains($u, "Commands:");
    testing.assertContains($u, "Positional arguments:");
    testing.assertContains($u, "--version");
}

# The help column lines up across every section, two spaces past the widest
# option string; one wider than HELP_LEFT_MAX puts its help on the next line,
# and an argument without help gets no trailing padding.
func testUsageAlignsHelpColumn() {
    def p as Parser init parser("t", "");
    $p = positional($p, "src", "the source");
    $p = flag($p, "out", "o", "", "the output");
    $p = boolFlag($p, "quiet", "q", "");
    $p.commands[] = Command{name: "go", help: "run it", parser: parser("go", "")};
    testing.assertEqual(
        usage($p),
        "Usage: t [options] src <command>\n" +
            "\nPositional arguments:\n" +
            "  src            the source\n" +
            "\nOptions:\n" +
            "  -h, --help     show this help and exit\n" +
            "  -o, --out OUT  the output\n" +
            "  -q, --quiet\n" +
            "\nCommands:\n" +
            "  go             run it\n");
    $p = flag($p, "a-very-long-option", "", "", "wide");
    def u as string init usage($p);
    testing.assertContains($u, "  -h, --help            show this help and exit\n");
    testing.assertContains(
        $u,
        "  --a-very-long-option A-VERY-LONG-OPTION\n                        wide\n");
}

func testUsageNargsForms() {
    testing.assertContains(usage(positionalOpt(parser("t", ""), "a", "", "")), "[a]");
    testing.assertContains(usage(positionalList1(parser("t", ""), "b", "")), "b [b ...]");
}

# --- private helpers ---

func testIsIntStr() {
    testing.assertTrue(isIntStr("42"));
    testing.assertFalse(isIntStr(""));
    testing.assertFalse(isIntStr("4a"));
}

func testIsShortFlag() {
    testing.assertTrue(isShortFlag("-x"));
    testing.assertFalse(isShortFlag("--x"));
    testing.assertFalse(isShortFlag("-5"));
    testing.assertFalse(isShortFlag("x"));
    testing.assertFalse(isShortFlag("-"));
}

func testIsLongFlag() {
    testing.assertTrue(isLongFlag("--x"));
    testing.assertFalse(isLongFlag("-x"));
    testing.assertFalse(isLongFlag("--"));
}

func testFindLookups() {
    def p as Parser init demo();
    testing.assertTrue(findLong($p, "name") >= 0);
    testing.assertEqual(findLong($p, "nope"), -1);
    testing.assertTrue(findShort($p, "n") >= 0);
    testing.assertEqual(findShort($p, "z"), -1);
    testing.assertEqual(findCommand($p, "x"), -1);
}

func testArgLabel() {
    def fa as Arg init Arg{
        name: "name",
        short: "n",
        kind: "flag",
        typ: "string",
        action: "store",
        fallback: "",
        hasDefault: false,
        required: false,
        nargs: "",
        choices: [],
        help: ""
    };
    def pa as Arg init Arg{
        name: "target",
        short: "",
        kind: "positional",
        typ: "string",
        action: "store",
        fallback: "",
        hasDefault: false,
        required: false,
        nargs: "",
        choices: [],
        help: ""
    };
    testing.assertEqual(argLabel($fa), "--name");
    testing.assertEqual(argLabel($pa), "target");
}

# --- error cases ---

func errBadChoice() {
    return parse(demo(), ["prog", "-m", "nope"]);
}
func errBadInt() {
    def p as Parser init intFlag(parser("t", ""), "n", "n", 0, "");
    return parse($p, ["prog", "--n", "abc"]);
}
func errBadFloat() {
    def p as Parser init floatFlag(parser("t", ""), "f", "f", 0.0, "");
    return parse($p, ["prog", "--f", "xx"]);
}
func errMissingPositional() {
    return parse(positional(parser("t", ""), "x", ""), ["prog"]);
}
func errMissingRequiredFlag() {
    return parse(required(flag(parser("t", ""), "k", "k", "", "")), ["prog"]);
}
func errMissingPlus() {
    return parse(positionalList1(parser("t", ""), "x", ""), ["prog"]);
}
func errExactNShort() {
    return parse(positionalN(parser("t", ""), "p", 2, ""), ["prog", "a"]);
}
func errUnknownLong() {
    return parse(demo(), ["prog", "--bogus", "x"]);
}
func errUnknownShort() {
    return parse(demo(), ["prog", "-Z"]);
}
func errUnknownCommand() {
    def sub as Parser init parser("a", "");
    return parse(command(parser("t", ""), "a", "", $sub), ["prog", "b"]);
}
func errMissingValueLong() {
    return parse(flag(parser("t", ""), "k", "k", "d", ""), ["prog", "--k"]);
}
func errMissingValueShort() {
    return parse(flag(parser("t", ""), "k", "k", "d", ""), ["prog", "-k"]);
}
func errExtraPositional() {
    return parse(positional(parser("t", ""), "x", ""), ["prog", "a", "b"]);
}
func errRequiredBeforeAdd() {
    return required(parser("t", ""));
}
func errChoicesBeforeAdd() {
    return choices(parser("t", ""), ["a"]);
}

func errSubcommandParentRequired() {
    def sub as Parser init positional(parser("add", "add"), "url", "");
    def top as Parser init required(flag(parser("git", ""), "token", "t", "", ""));
    $top = command($top, "add", "", $sub);
    return parse($top, ["prog", "add", "http://x"]);
}
func errBoolInlineBad() {
    return parse(boolFlag(parser("t", ""), "verbose", "v", ""), ["prog", "--verbose=yes"]);
}
func errCountInline() {
    return parse(countFlag(parser("t", ""), "verbose", "v", ""), ["prog", "--verbose=3"]);
}

func testErrorsThrow() {
    testing.assertThrows("errSubcommandParentRequired", "args");
    testing.assertThrows("errBoolInlineBad", "args");
    testing.assertThrows("errCountInline", "args");
    testing.assertThrows("errBadChoice", "args");
    testing.assertThrows("errBadInt", "args");
    testing.assertThrows("errBadFloat", "args");
    testing.assertThrows("errMissingPositional", "args");
    testing.assertThrows("errMissingRequiredFlag", "args");
    testing.assertThrows("errMissingPlus", "args");
    testing.assertThrows("errExactNShort", "args");
    testing.assertThrows("errUnknownLong", "args");
    testing.assertThrows("errUnknownShort", "args");
    testing.assertThrows("errUnknownCommand", "args");
    testing.assertThrows("errMissingValueLong", "args");
    testing.assertThrows("errMissingValueShort", "args");
    testing.assertThrows("errExtraPositional", "args");
    testing.assertThrows("errRequiredBeforeAdd", "args");
    testing.assertThrows("errChoicesBeforeAdd", "args");
}

# --- accessors on absent keys ---

func testAccessorsAbsent() {
    def r as Result init parse(parser("t", ""), ["prog"]);
    testing.assertEqual(asString($r, "nope"), "");
    testing.assertEqual(asInt($r, "nope"), 0);
    testing.assertEqual(asFloat($r, "nope"), 0.0);
    testing.assertFalse(asBool($r, "nope"));
    testing.assertEqual(len(asList($r, "nope")), 0);
    testing.assertEqual(count($r, "nope"), 0);
    testing.assertFalse(has($r, "nope"));
}

# --- subcommand dispatch ---

func cmdAdd(r as Result) {
    return "added:" + asString($r, "name");
}
func cmdRemove(r as Result) {
    return "removed";
}

func twoCmdParser() {
    def p as Parser init parser("tool", "");
    def addSub as Parser init parser("add", "");
    $addSub = positional($addSub, "name", "");
    $p = command($p, "add", "", $addSub);
    def rmSub as Parser init parser("remove", "");
    $p = command($p, "remove", "", $rmSub);
    return $p;
}

func testDispatchRoutesToHandler() {
    def r as Result init parse(twoCmdParser(), ["tool", "add", "gadget"]);
    def h as map of string to func init {"add": cmdAdd, "remove": cmdRemove};
    testing.assertEqual(dispatch($r, $h), "added:gadget");
}

func testDispatchRoutesSecond() {
    def r as Result init parse(twoCmdParser(), ["tool", "remove"]);
    def h as map of string to func init {"add": cmdAdd, "remove": cmdRemove};
    testing.assertEqual(dispatch($r, $h), "removed");
}

# A handler map of func literals: each reads what it captured (a setting the
# program computed before dispatch) and returns an exit code.
func testDispatchLiteralHandlers() {
    def stock as map of string to int init {"gadget": 3};
    def strict as bool init true;
    def h as map of string to func init {
        "add": func(r as Result) as int {
            def name as string init asString($r, "name");
            if (maps.has($stock, $name)) {
                return $stock[$name];
            }
            if ($strict) {
                return 2;
            }
            return 0;
        },
        "remove": func(r as Result) as int {
            return 0;
        }
    };
    testing.assertEqual(dispatch(parse(twoCmdParser(), ["tool", "add", "gadget"]), $h), 3);
    testing.assertEqual(dispatch(parse(twoCmdParser(), ["tool", "add", "other"]), $h), 2);
    testing.assertEqual(dispatch(parse(twoCmdParser(), ["tool", "remove"]), $h), 0);
}

func testDispatchDoneReturnsNull() {
    def r as Result init parse(twoCmdParser(), ["tool", "--help"]);
    def h as map of string to func init {"add": cmdAdd};
    testing.assertEqual(convert.typeOf(dispatch($r, $h)), "null");
}

func errDispatchNoHandler() {
    def r as Result init parse(twoCmdParser(), ["tool", "add", "x"]);
    def h as map of string to func init {"remove": cmdRemove};
    dispatch($r, $h);
}

func errDispatchNoCommand() {
    def r as Result init parse(parser("tool", ""), ["tool"]);
    def h as map of string to func init {};
    dispatch($r, $h);
}

func testDispatchErrors() {
    testing.assertThrows("errDispatchNoHandler", "args");
    testing.assertThrows("errDispatchNoCommand", "args");
}

# --- definition checks and option-looking values ---

func dupLong() {
    return flag(flag(parser("d", "d"), "x", "", "", "h"), "x", "", "", "h");
}

func dupShort() {
    return flag(flag(parser("d", "d"), "x", "a", "", "h"), "y", "a", "", "h");
}

func dupPositional() {
    return positional(flag(parser("d", "d"), "file", "", "", "h"), "file", "h");
}

func longShort() {
    return flag(parser("d", "d"), "x", "ab", "", "h");
}

func builtinHelp() {
    return boolFlag(parser("d", "d"), "help", "", "h");
}

func builtinShortH() {
    return flag(parser("d", "d"), "host", "h", "", "h");
}

# A second definition with the same long name or short letter is refused: it
# would be silently unreachable.
func testDuplicateDefinitionsRejected() {
    testing.assertThrows("dupLong", "args");
    testing.assertThrows("dupShort", "args");
    testing.assertThrows("dupPositional", "args");
    testing.assertThrows("longShort", "args");
    testing.assertThrows("builtinHelp", "args");
    testing.assertThrows("builtinShortH", "args");
}

func nameSwallowsFlag() {
    return parse(demo(), ["prog", "--name", "--loud"]);
}

func shortSwallowsFlag() {
    return parse(demo(), ["prog", "-n", "-l"]);
}

func nameSwallowsTerminator() {
    return parse(demo(), ["prog", "--name", "--"]);
}

# `--name --loud` does not take "--loud" as the name; an option-looking value
# has to be passed in the `=` form.
func testOptionLookingValueRefused() {
    testing.assertThrows("nameSwallowsFlag", "args");
    testing.assertThrows("shortSwallowsFlag", "args");
    testing.assertThrows("nameSwallowsTerminator", "args");
    testing.assertEqual(asString(parse(demo(), ["prog", "--name=--loud"]), "name"), "--loud");
    testing.assertEqual(asString(parse(demo(), ["prog", "-n--loud"]), "name"), "--loud");
    testing.assertEqual(asInt(parse(demo(), ["prog", "--count", "-5"]), "count"), -5);
    testing.assertEqual(asString(parse(demo(), ["prog", "--name", "-"]), "name"), "-");
}

# A required list or count flag must be given; required() on a positional that
# is optional by definition is refused when the parser is built.
func requiredListMissing() {
    def p as Parser init required(listFlag(parser("t", ""), "inc", "I", "include dir"));
    parse($p, ["t"]);
}
func requiredCountMissing() {
    def p as Parser init required(countFlag(parser("t", ""), "verbose", "v", "verbosity"));
    parse($p, ["t"]);
}
func requiredOptPositional() {
    required(positionalOpt(parser("t", ""), "out", "-", "output"));
}
func requiredListPositional() {
    required(positionalList(parser("t", ""), "files", "inputs"));
}
func testRequiredOnListCountAndOptionalPositionals() {
    testing.assertThrows("requiredListMissing", "args");
    testing.assertThrows("requiredCountMissing", "args");
    testing.assertThrows("requiredOptPositional", "args");
    testing.assertThrows("requiredListPositional", "args");
    def p as Parser init required(listFlag(parser("t", ""), "inc", "I", "include dir"));
    $p = required(countFlag($p, "verbose", "v", "verbosity"));
    def r as Result init parse($p, ["t", "-I", "a", "-v", "-I", "b"]);
    testing.assertEqual(asList($r, "inc"), ["a", "b"]);
    testing.assertEqual(count($r, "verbose"), 1);
}

# Definitions that could never match are refused when they are made: a digit
# short flag ("-1" reads as a negative number), positionalN with a count below
# 1, and a flag named "version" next to the built-in --version.
func digitShortFlag() {
    boolFlag(parser("t", ""), "one", "1", "digit short");
}
func positionalNZero() {
    positionalN(parser("t", ""), "pair", 0, "n");
}
func positionalNNegative() {
    positionalN(parser("t", ""), "pair", -1, "n");
}
func versionFlagThenVersion() {
    version(flag(parser("t", ""), "version", "", "x", "my version flag"), "1.0");
}
func versionThenVersionFlag() {
    flag(version(parser("t", ""), "1.0"), "version", "", "x", "my version flag");
}
func testUnmatchableDefinitionsRejected() {
    testing.assertThrows("digitShortFlag", "args");
    testing.assertThrows("positionalNZero", "args");
    testing.assertThrows("positionalNNegative", "args");
    testing.assertThrows("versionFlagThenVersion", "args");
    testing.assertThrows("versionThenVersionFlag", "args");
    # A flag named version is fine without version(), and the reverse.
    def r as Result init parse(
        flag(parser("t", ""), "version", "", "x", "v"),
        ["t", "--version=2"]);
    testing.assertEqual(asString($r, "version"), "2");
    testing.assertTrue(parse(version(parser("t", ""), "1.0"), ["t", "--version"]).done);
}

func parseMillis(n as int) {
    def p as Parser init listFlag(parser("t", ""), "inc", "I", "include dir");
    def argv as list of string init ["t"];
    for (def i in 0..$n) {
        $argv[] = "-I";
        $argv[] = "dir{$i}";
    }
    def t0 as time.Time init time.now();
    def r as Result init parse($p, $argv);
    def ms as int init time.milliseconds(time.sub(time.now(), $t0));
    testing.assertEqual(len(asList($r, "inc")), $n);
    return $ms;
}

# A parse is linear in the number of tokens: the Result is updated in place, not
# copied per token. Before, 8000 repeated -I took about 20 times as long as 1000.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testParseLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillis(1000);
        def big as int init parseMillis(8000);
        if ($big < 12 * $small + 300) {
            break;
        }
        $tries[] = "1000 in {$small} ms, 8000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# --- definitions that could never match -----------------------------------

func duplicateCommand() {
    def p as Parser init command(parser("p", "p"), "s", "one", parser("s", "s"));
    command($p, "s", "two", parser("s", "s"));
}
func emptyCommand() {
    command(parser("p", "p"), "", "h", parser("s", "s"));
}
func optionCommand() {
    command(parser("p", "p"), "--add", "h", parser("s", "s"));
}
func commandAfterPositional() {
    command(positional(parser("p", "p"), "must", "h"), "s", "s", parser("s", "s"));
}
func positionalAfterCommand() {
    positionalOpt(command(parser("p", "p"), "s", "s", parser("s", "s")), "x", "", "h");
}
func positionalAfterList() {
    positional(positionalList(parser("p", "p"), "l", "h"), "must", "h");
}
func optionalAfterList1() {
    positionalOpt(positionalList1(parser("p", "p"), "l", "h"), "x", "", "h");
}
func requiredAfterOptional() {
    positional(positionalOpt(parser("p", "p"), "x", "d", "h"), "must", "h");
}
func countAfterOptional() {
    positionalN(positionalOpt(parser("p", "p"), "x", "d", "h"), "two", 2, "h");
}
func testUnreachableDefinitionsAreRefused() {
    testing.assertThrows("duplicateCommand", "args");
    testing.assertThrows("emptyCommand", "args");
    testing.assertThrows("optionCommand", "args");
    testing.assertThrows("commandAfterPositional", "args");
    testing.assertThrows("positionalAfterCommand", "args");
    testing.assertThrows("positionalAfterList", "args");
    testing.assertThrows("optionalAfterList1", "args");
    testing.assertThrows("requiredAfterOptional", "args");
    testing.assertThrows("countAfterOptional", "args");
    # what stays allowed: optional and variadic positionals after required ones
    def p as Parser init positional(parser("p", "p"), "a", "h");
    $p = positionalOpt($p, "b", "B", "h");
    $p = positionalOpt($p, "c", "C", "h");
    $p = positionalList($p, "rest", "h");
    def r as Result init parse($p, ["p", "1", "2", "3", "4"]);
    testing.assertEqual([asString($r, "b"), asString($r, "c")], ["2", "3"]);
    testing.assertEqual(asList($r, "rest"), ["4"]);
}

func testSubcommandDefaultWins() {
    def sub as Parser init flag(parser("s", "s"), "out", "o", "subdef", "h");
    def p as Parser init flag(parser("p", "p"), "out", "o", "parentdef", "h");
    $p = command($p, "s", "s", $sub);
    $p = command($p, "t", "t", parser("t", "t"));
    testing.assertEqual(asString(parse($p, ["p", "s"]), "out"), "subdef");
    testing.assertEqual(asString(parse($p, ["p", "t"]), "out"), "parentdef");
    testing.assertEqual(asString(parse($p, ["p", "--out", "x", "s"]), "out"), "x");
    testing.assertEqual(asString(parse($p, ["p", "-o", "x", "s", "-o", "y"]), "out"), "y");
}
