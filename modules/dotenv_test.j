# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# dotenv_test.j - white-box tests for dotenv.j's parser. Run with:
#
#     jennifer test modules/dotenv_test.j
#
# The overlay splices dotenv.j in first, so these tests reach its private helpers
# (parseValue, unquoteDouble, unquoteSingle, stripInlineComment, unescape,
# interpolate, parseWithBase, closingDoubleIndex, validProfile) and the exported
# parse by bare identifier. The file + environment paths (read / load / the
# cascade loaders: readCascade / resolve / loadCascade / autoload) are verified in
# the Go suite (TestDotenv, TestDotenvCascade). dotenv.j already `use`s fs /
# strings / os / path / regex / maps, so the overlay only adds testing.
use testing;
use encoding;
use time;
use os;
use convert;
use math;

# writeSecret writes a .env file the way a secret is kept: mode 0600, which
# the reading functions require (M32.23).
func writeSecret(p as string, text as string) {
    fs.writeString($p, $text);
    fs.chmod($p, 0o600);
}

func testBasic() {
    def m as map of string to string init parse("A=1\nB=two");
    testing.assertEqual($m["A"], "1");
    testing.assertEqual($m["B"], "two");
    testing.assertEqual(len($m), 2);
}

func testCommentsAndBlanks() {
    def m as map of string to string init parse("# comment\n\nA=1\n   \n# again\nB=2");
    testing.assertEqual(len($m), 2);
    testing.assertEqual($m["A"], "1");
    testing.assertEqual($m["B"], "2");
}

func testExportPrefix() {
    def m as map of string to string init parse("export A=1\nexport   B=2");
    testing.assertEqual($m["A"], "1");
    testing.assertEqual($m["B"], "2");
}

func testInlineComment() {
    def m as map of string to string init parse("A=value # trailing\nB=plain");
    testing.assertEqual($m["A"], "value");
    testing.assertEqual($m["B"], "plain");
}

func testSingleQuotesLiteral() {
    def m as map of string to string init parse("A='hello world'\nB='keep # hash'\nC='a\\nb'");
    testing.assertEqual($m["A"], "hello world");
    testing.assertEqual($m["B"], "keep # hash"); # no inline-comment strip inside quotes
    testing.assertEqual($m["C"], "a\\nb"); # single quotes are literal: backslash-n, not newline
}

func testDoubleQuotesEscapes() {
    def m as map of string to string init parse("A=\"hello world\"\nB=\"line1\\nline2\"\n" +
        "C=\"tab\\there\"");
    testing.assertEqual($m["A"], "hello world");
    testing.assertEqual($m["B"], "line1\nline2"); # \n expands to a newline
    testing.assertEqual($m["C"], "tab\there");
}

func testValueWithEquals() {
    def m as map of string to string init parse("URL=key=val&x=y");
    testing.assertEqual($m["URL"], "key=val&x=y");
}

func testEmptyValues() {
    def m as map of string to string init parse("EMPTY=\nQUOTED=\"\"");
    testing.assertEqual($m["EMPTY"], "");
    testing.assertEqual($m["QUOTED"], "");
}

func noEquals() {
    parse("A=1\nJUSTAKEY\nB=2");
}

func emptyKey() {
    parse("=noKey");
}

# A line with no `=` or an empty key is malformed input, not skipped.
func testNoEqualsOrEmptyKeyThrows() {
    testing.assertThrows("noEquals", "dotenv");
    testing.assertThrows("emptyKey", "dotenv");
    try {
        noEquals();
    } catch (e) {
        testing.assertEqual($e.line, 2);
    }
}

func unterminatedSingle() {
    parse("A='open\nB=1");
}

func junkAfterDouble() {
    parse("B=\"x\" trailing junk");
}

func junkAfterSingle() {
    parse("B='x'y");
}

func junkAfterMultiline() {
    parse("B=\"x\ny\"z");
}

func unknownEscape() {
    parse("C=\"a\\qb\"");
}

func trailingBackslashLine() {
    parse("C=\"a\\\nb\"");
}

# Unterminated single quotes, text after a closing quote and unknown escapes are
# errors, never silently accepted or dropped.
func testMalformedQuotesThrow() {
    testing.assertThrows("unterminatedSingle", "dotenv");
    testing.assertThrows("junkAfterDouble", "dotenv");
    testing.assertThrows("junkAfterSingle", "dotenv");
    testing.assertThrows("junkAfterMultiline", "dotenv");
    testing.assertThrows("unknownEscape", "dotenv");
    testing.assertThrows("trailingBackslashLine", "dotenv");
}

# A comment after a closing quote is still allowed, and \\ / \" escape.
func testCommentAfterQuote() {
    def text as string init "A=\"x\" # c\nB='y'   # c\nC=\"m\nn\" # c\n";
    def m as map of string to string init parse($text + "D=\"q\\\"\\\\\"");
    testing.assertEqual($m["A"], "x");
    testing.assertEqual($m["B"], "y");
    testing.assertEqual($m["C"], "m\nn");
    testing.assertEqual($m["D"], "q\"\\");
}

# A long multi-line double-quoted value parses in linear time (a quadratic
# parse takes minutes for 2000 lines).
func testLongMultilineIsLinear() {
    def body as string init "K=\"" +
        strings.replicate("line of a long pem value abcdefghijklmnopqrstuvwxyz\n", 4000) +
        "\"\nZ=1";
    def t0 as int init time.unixMilliseconds(time.now());
    def m as map of string to string init parse($body);
    testing.assertTrue(time.unixMilliseconds(time.now()) - $t0 < timeBudget(5000));
    testing.assertEqual($m["Z"], "1");
    testing.assertEqual(len($m["K"]), 4000 * 52);
}

func testDuplicateLaterWins() {
    def m as map of string to string init parse("A=1\nA=2");
    testing.assertEqual($m["A"], "2");
}

func testCrlf() {
    def m as map of string to string init parse("A=1\r\nB=2\r\n");
    testing.assertEqual($m["A"], "1");
    testing.assertEqual($m["B"], "2");
}

func testHelpers() {
    testing.assertEqual(unescape("n", 1), "\n");
    testing.assertEqual(unescape("t", 1), "\t");
    testing.assertEqual(stripInlineComment("val # c"), "val");
    testing.assertEqual(stripInlineComment("val"), "val");
    testing.assertEqual(unquoteSingle("'abc'", 1, "A='abc'"), "abc");
    testing.assertEqual(unquoteDouble("\"a\\tb\"", 1), "a\tb");
    testing.assertEqual(parseValue("  bare  "), "bare");
}

func testEnvNameValidation() {
    testing.assertTrue(validEnvName("PATH_2"));
    testing.assertTrue(validEnvName("_x"));
    testing.assertFalse(validEnvName("2BAD"));
    testing.assertFalse(validEnvName("A=B"));
    testing.assertFalse(validEnvName(""));
}

# --- interpolation ----------------------------------------------------------

func testInterpolationBackward() {
    # A later value references an earlier key; the resolved value substitutes.
    def m as map of string to string init parse("HOST=example.com\nURL=http://$\{HOST\}/x");
    testing.assertEqual($m["URL"], "http://example.com/x");
}

func testInterpolationForwardIsEmpty() {
    # Backward-reference only: a reference to a not-yet-defined key yields "".
    def m as map of string to string init parse("URL=http://$\{HOST\}/x\nHOST=example.com");
    testing.assertEqual($m["URL"], "http:///x");
}

func testInterpolationInDoubleQuotes() {
    def m as map of string to string init parse("A=1\nB=\"v$\{A\}v\"");
    testing.assertEqual($m["B"], "v1v");
}

func testInterpolationNotInSingleQuotes() {
    def m as map of string to string init parse("A=1\nB='v$\{A\}v'");
    testing.assertEqual($m["B"], 'v${A}v'); # single quotes never interpolate
}

func testInterpolationInvalidRefIsLiteral() {
    # `${` with no valid env name is kept literal, not treated as an empty ref.
    def m as map of string to string init parse("A=$\{1BAD\}\nB=$\{no close");
    testing.assertEqual($m["A"], '${1BAD}');
    testing.assertEqual($m["B"], '${no close');
}

func testNoCommandSubstitution() {
    # `$(...)` and a lone `$` are plain characters - never executed or expanded.
    def m as map of string to string init parse("A=$(echo hi)\nB=cost is $5");
    testing.assertEqual($m["A"], "$(echo hi)");
    testing.assertEqual($m["B"], "cost is $5");
}

func testInterpolateHelper() {
    def acc as map of string to string init {"X": "9"};
    testing.assertEqual(interpolate('a${X}b', $acc), "a9b");
    testing.assertEqual(interpolate('none${MISSING}here', $acc), "nonehere"); # undefined -> ""
    testing.assertEqual(interpolate("plain", $acc), "plain");
}

# --- multi-line double-quoted values ----------------------------------------

func testMultilineDoubleQuoted() {
    def m as map of string to string init parse("A=\"line1\nline2\nline3\"\nB=after");
    testing.assertEqual($m["A"], "line1\nline2\nline3");
    testing.assertEqual($m["B"], "after"); # parsing resumes after the closing line
}

func testMultilineWithInterpolation() {
    def m as map of string to string init parse("H=host\nA=\"top\n$\{H\}\nbot\"");
    testing.assertEqual($m["A"], "top\nhost\nbot");
}

func testUnterminatedMultilineThrows() {
    testing.assertThrows("unterminatedBody", "dotenv");
}

func unterminatedBody() {
    parse("A=\"open\nstill open\n");
}

func testClosingDoubleIndex() {
    testing.assertEqual(closingDoubleIndex("\"abc\""), 4); # closing quote at index 4
    testing.assertEqual(closingDoubleIndex("\"no close"), -1); # not closed
    testing.assertEqual(closingDoubleIndex("\"a\\\"b\""), 5); # an escaped \" is not the close
}

# --- profile validation + cascade base ---------------------------------------

func testValidProfile() {
    testing.assertTrue(validProfile("production"));
    testing.assertTrue(validProfile("staging-2"));
    testing.assertTrue(validProfile("dev_1"));
    testing.assertFalse(validProfile(""));
    testing.assertFalse(validProfile("../../etc")); # traversal blocked
    testing.assertFalse(validProfile("a/b"));
    testing.assertFalse(validProfile("with space"));
}

func testParseWithBaseLaterWins() {
    def base as map of string to string init {"A": "1", "B": "2"};
    def m as map of string to string init parseWithBase("B=override\nC=3", $base);
    testing.assertEqual($m["A"], "1"); # inherited from base
    testing.assertEqual($m["B"], "override"); # this text overrides base
    testing.assertEqual($m["C"], "3"); # new key
}

func testParseWithBaseInterpolatesBase() {
    # A `${VAR}` resolves against an earlier cascade file's keys (the base map).
    def base as map of string to string init {"HOST": "h1"};
    def m as map of string to string init parseWithBase('URL=${HOST}/p', $base);
    testing.assertEqual($m["URL"], "h1/p");
}

# --- file-backed functions (read / load / cascade / autoload) via temp files ---
# dotenv.j `use`s fs / os / path / maps, so the overlay reaches them directly.

func testReadFromFile() {
    def p as string init fs.makeTempFile("", "env-", ".env");
    fs.writeString($p, "FOO=bar\nNUM=42\n# a comment\nEMPTY=\n");
    def m as map of string to string init read($p);
    fs.remove($p);
    testing.assertEqual($m["FOO"], "bar");
    testing.assertEqual($m["NUM"], "42");
    testing.assertEqual($m["EMPTY"], "");
}

func testLoadSetsProcessEnv() {
    def p as string init fs.makeTempFile("", "env-load-", ".env");
    fs.writeString($p, "DOTENV_OVERLAY_VAR=hello\n");
    load($p);
    fs.remove($p);
    testing.assertEqual(os.getEnv("DOTENV_OVERLAY_VAR"), "hello");
    os.unsetEnv("DOTENV_OVERLAY_VAR");
}

func testCascadeResolveAndLoad() {
    def dir as string init fs.makeTempDir("", "envdir-");
    writeSecret(path.join($dir, ".env"), "A=base\nB=base\n");
    writeSecret(path.join($dir, ".env.dev"), "B=dev\nC=dev\n");
    # resolve / readCascade: the profile file overlays the base.
    def m as map of string to string init resolve($dir, "dev");
    testing.assertEqual($m["A"], "base");
    testing.assertEqual($m["B"], "dev");
    testing.assertEqual($m["C"], "dev");
    def rc as map of string to string init readCascade($dir, "dev");
    testing.assertTrue(maps.has($rc, "A"));
    # loadCascade applies it to the environment.
    loadCascade($dir, "dev");
    testing.assertEqual(os.getEnv("C"), "dev");
    os.unsetEnv("C");
    fs.removeAll($dir);
}

func testAutoloadUsesEnvProfile() {
    def dir as string init fs.makeTempDir("", "envauto-");
    writeSecret(path.join($dir, ".env"), "AUTO_A=1\n");
    os.setEnv("JENNIFER_ENV", "prod");
    writeSecret(path.join($dir, ".env.prod"), "AUTO_B=2\n");
    autoload($dir);
    os.unsetEnv("JENNIFER_ENV");
    fs.removeAll($dir);
    testing.assertEqual(os.getEnv("AUTO_A"), "1");
    testing.assertEqual(os.getEnv("AUTO_B"), "2");
    os.unsetEnv("AUTO_A");
    os.unsetEnv("AUTO_B");
}

# An invalid cascade profile name is rejected.
func badProfile() {
    def dir as string init fs.makeTempDir("", "envbad-");
    return readCascade($dir, "has spaces!");
}
func testInvalidProfileThrows() {
    testing.assertThrows("badProfile", "dotenv");
}

# A variable set to the empty string in the real environment is set: it wins over
# the file value in resolve and is left alone by loadCascade. Only an unset one
# takes the file value.
func testEmptyRealEnvIsSet() {
    def dir as string init fs.makeTempDir("", "envempty-");
    writeSecret(path.join($dir, ".env"), "DOTENV_EMPTY_SET=file\nDOTENV_UNSET=file\n");
    os.setEnv("DOTENV_EMPTY_SET", "");
    os.unsetEnv("DOTENV_UNSET");
    def m as map of string to string init resolve($dir, "");
    testing.assertEqual($m["DOTENV_EMPTY_SET"], "");
    testing.assertEqual($m["DOTENV_UNSET"], "file");
    loadCascade($dir, "");
    testing.assertEqual(os.getEnv("DOTENV_EMPTY_SET"), "");
    testing.assertEqual(os.getEnv("DOTENV_UNSET"), "file");
    os.unsetEnv("DOTENV_EMPTY_SET");
    os.unsetEnv("DOTENV_UNSET");
    fs.removeAll($dir);
}

# A carriage return inside a value is kept; only a CRLF line ending goes.
func testCarriageReturnInValueKept() {
    def m as map of string to string init parse("K='a\rb'\r\nL=\"c\rd\"\r\nM=x\r\n");
    testing.assertEqual($m["K"], "a\rb");
    testing.assertEqual($m["L"], "c\rd");
    testing.assertEqual($m["M"], "x");
}

# A key is a letter or `_`, then letters, digits, `_` or `.`.
func testInvalidKeyRefused() {
    testing.assertThrowsArgs("parse", ["FOO BAR=1"], "dotenv");
    testing.assertThrowsArgs("parse", ["A-B=1"], "dotenv");
    testing.assertThrowsArgs("parse", ["1A=1"], "dotenv");
    testing.assertEqual(parse("app.port=1")["app.port"], "1");
}

# `${VAR}` expansion that doubles a value line by line stops at the cap.
func testExpansionCapped() {
    def lines as list of string init ["A=xxxxxxxx"];
    def prev as string init "A";
    for (def i in 0..23) {
        $lines[] = "K{$i}=" + '${' + $prev + '}${' + $prev + "\}";
        $prev = "K{$i}";
    }
    testing.assertThrowsArgs("parse", [strings.join($lines, "\n")], "limit");
    # below the cap the same shape still expands
    testing.assertEqual(len(parse(strings.join($lines[..10], "\n"))["K8"]), 8 * 512);
}

# Many unclosed `${` scan the value once (each one rescanned the rest of the
# value, 320k took seconds): they cost less than the same count of references.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a rescan per `${` fails all three.
func testUnclosedReferencesLinear() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def t0 as int init time.unixMilliseconds(time.now());
        def a as map of string to string init parse("A=1\nK=" + strings.replicate('${A}', 160000));
        def t1 as int init time.unixMilliseconds(time.now());
        def b as map of string to string init parse("K=" + strings.replicate('${', 320000));
        def t2 as int init time.unixMilliseconds(time.now());
        testing.assertEqual(len($a["K"]), 160000);
        testing.assertEqual(len($b["K"]), 640000);
        if ($t2 - $t1 < 2 * ($t1 - $t0) + 100) {
            break;
        }
        $tries[] = "closed {$t1 - $t0} ms, unclosed {$t2 - $t1} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# timeBudget stretches a wall-clock upper bound by $JENNIFER_TEST_SLOWDOWN (a
# number >= 1, default 1; CI sets it on its slow jobs and the release
# workflow's QEMU rows). Any other value fails the test. Lower bounds are never
# stretched.
func timeBudget(ms as int) as int {
    def name as string init "JENNIFER_TEST_SLOWDOWN";
    def v as string init os.getEnv($name);
    if ($v == "") {
        return $ms;
    }
    def f as float init 0.0;
    try {
        $f = convert.toFloat($v);
    } catch (e) {
        if ($e.kind != "convert") {
            throw $e;
        }
    }
    testing.assertEqual("{$name}={$v} is >= 1: {$f >= 1.0}", "{$name}={$v} is >= 1: true");
    return math.ceil($ms * $f);
}

# caughtKind runs loadCascade on dir and returns the kind it throws, or "".
func caughtKind(dir as string, opts as Options) {
    try {
        loadCascade($dir, "", $opts);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# M32.23: a cascade layer others can read is refused with kind "dotenv"
# before any variable is set, and read with allowInsecureFiles.
func testCascadeRefusesReadableFile() {
    def dir as string init fs.makeTempDir("", "envsecure-");
    writeSecret(path.join($dir, ".env"), "DOTENV_M3223_A=base\n");
    fs.writeString(path.join($dir, ".env.local"), "DOTENV_M3223_B=local\n");
    fs.chmod(path.join($dir, ".env.local"), 0o644);
    os.unsetEnv("DOTENV_M3223_A");
    os.unsetEnv("DOTENV_M3223_B");
    testing.assertEqual(caughtKind($dir, Options{}), "dotenv");
    testing.assertFalse(os.hasEnv("DOTENV_M3223_A"));
    testing.assertEqual(caughtKind($dir, Options{allowInsecureFiles: true}), "");
    testing.assertEqual(os.getEnv("DOTENV_M3223_B"), "local");
    os.unsetEnv("DOTENV_M3223_A");
    os.unsetEnv("DOTENV_M3223_B");
    fs.removeAll($dir);
}

# read refuses a group-readable file too; a missing one keeps its filesystem
# error, not "dotenv".
func testReadRefusesReadableFile() {
    def dir as string init fs.makeTempDir("", "envread-");
    def p as string init path.join($dir, "app.env");
    fs.writeString($p, "K=v\n");
    fs.chmod($p, 0o640);
    def kind as string init "";
    try {
        read($p);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "dotenv");
    testing.assertEqual(read($p, Options{allowInsecureFiles: true})["K"], "v");
    $kind = "";
    try {
        read(path.join($dir, "missing.env"));
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertNotEqual($kind, "dotenv");
    testing.assertNotEqual($kind, "");
    fs.removeAll($dir);
}

func resolveKind(env as map of string to string) {
    try {
        resolveFiles($env);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# resolveFiles: NAME_FILE becomes NAME with the file's content, one trailing
# newline dropped; both names set, a missing file and a readable file throw
# "dotenv"; other keys pass through.
func testResolveFiles() {
    def dir as string init fs.makeTempDir("", "envfiles-");
    def pw as string init path.join($dir, "pw");
    writeSecret($pw, "s3cret\n");
    def crlf as string init path.join($dir, "crlf");
    writeSecret($crlf, "tok\r\n");
    def two as string init path.join($dir, "two");
    writeSecret($two, "line\n\n");
    def out as map of string to string init resolveFiles({
        "DB_PASSWORD_FILE": $pw,
        "TOKEN_FILE": $crlf,
        "NOTE_FILE": $two,
        "PORT": "8080",
        "_FILE": "kept"
    });
    testing.assertEqual(
        $out,
        {
            "DB_PASSWORD": "s3cret",
            "TOKEN": "tok",
            "NOTE": "line\n",
            "PORT": "8080",
            "_FILE": "kept"
        });
    testing.assertEqual(resolveKind({"DB_PASSWORD": "x", "DB_PASSWORD_FILE": $pw}), "dotenv");
    testing.assertEqual(resolveKind({"DB_PASSWORD_FILE": path.join($dir, "missing")}), "dotenv");
    def open as string init path.join($dir, "open");
    fs.writeString($open, "x\n");
    fs.chmod($open, 0o644);
    testing.assertEqual(resolveKind({"KEY_FILE": $open}), "dotenv");
    testing.assertEqual(
        resolveFiles({"KEY_FILE": $open}, Options{allowInsecureFiles: true}),
        {"KEY": "x"});
    fs.removeAll($dir);
}

# A parse error names the line and column, never the line's text: a malformed
# line is often a secret value.
func testParseErrorsQuoteNoText() {
    for (def c in [
        [
            "PASSWORD=\"a\"hunter2secret",
            "line 1, column 13: unexpected text after the closing quote"
        ],
        [
            "X=1\nPASSWORD='a'hunter2secret",
            "line 2, column 13: unexpected text after the closing quote"
        ],
        [
            "A=\"multi\nline\"hunter2secret  ",
            "line 2, column 6: unexpected text after the closing quote"
        ],
        ["PASSWORD=\"a\\qhunter2secret\"", "line 1: unknown escape in a double-quoted value"],
        ["  export   hunter2 secret=x", "line 1, column 12: invalid key"]
    ]) {
        try {
            parse($c[0]);
            throw Error{kind: "missed", message: $c[1]};
        } catch (e) {
            testing.assertEqual($e.kind, "dotenv");
            testing.assertContains($e.message, $c[1]);
            testing.assertFalse(strings.contains($e.message, "hunter2"));
        }
    }
}

# A directory is refused without the allowInsecureFiles hint, which reads no
# directory; a readable regular file keeps it.
func testDirectoryRefusedWithoutHint() {
    def dir as string init fs.makeTempDir("", "envdir-");
    def wide as string init path.join($dir, "wide.env");
    fs.writeString($wide, "K=v\n");
    fs.chmod($wide, 0o644);
    for (def c in [[$dir, "false"], [$wide, "true"]]) {
        try {
            read($c[0]);
            throw Error{kind: "missed", message: $c[0]};
        } catch (e) {
            testing.assertEqual($e.kind, "dotenv");
            testing.assertEqual(
                convert.toString(strings.contains($e.message, "allowInsecureFiles")),
                $c[1]);
        }
    }
    fs.removeAll($dir);
}

# A file with one name or value the environment cannot take sets nothing.
func testLoadSetsAllOrNothing() {
    def dir as string init fs.makeTempDir("", "envpart-");
    defer fs.removeAll($dir);
    def p as string init path.join($dir, ".env");
    for (def bad in ["app.port=2", "DOTENV_NUL=a\u0000b"]) {
        writeSecret($p, "DOTENV_PART=1\n" + $bad + "\n");
        testing.assertThrowsArgs("load", [$p], "dotenv");
        testing.assertFalse(os.hasEnv("DOTENV_PART"));
        testing.assertThrowsArgs("loadCascade", [$dir, ""], "dotenv");
        testing.assertFalse(os.hasEnv("DOTENV_PART"));
    }
}

# White space inside an open quote belongs to the value on every line, the first
# one too.
func testMultiLineKeepsTrailingSpace() {
    testing.assertEqual(parse("K=\"abc  \ndef  \"")["K"], "abc  \ndef  ");
    testing.assertEqual(parse("  export K =  \"  a\t\r\n\"")["K"], "  a\t\n");
}

# A comment after `=` and white space leaves the value empty; without the white
# space the `#` is the value's.
func testCommentAfterEmptyValue() {
    testing.assertEqual(
        parse("K= # none\nL=\t#x\nM=#abc\nN=a#b\nO= '#q' # c"),
        {"K": "", "L": "", "M": "#abc", "N": "a#b", "O": "#q"});
}

# A file that is not UTF-8 is one kind however it is read, and resolveFiles
# names the variable.
func testInvalidUtf8IsADotenvError() {
    def dir as string init fs.makeTempDir();
    defer fs.removeAll($dir);
    def p as string init path.join($dir, "secret");
    fs.writeBytes($p, encoding.fromText("hex", "fffe"));
    fs.chmod($p, 0o600);
    for (def insecure in [false, true]) {
        def opts as Options init Options{allowInsecureFiles: $insecure};
        testing.assertThrowsArgs("read", [$p, $opts], "dotenv");
        try {
            resolveFiles({"TOKEN_FILE": $p}, $opts);
            throw Error{kind: "missed", message: "a file that is not UTF-8"};
        } catch (e) {
            testing.assertEqual($e.kind, "dotenv");
            testing.assertContains($e.message, "resolveFiles: TOKEN_FILE: ");
        }
    }
}
