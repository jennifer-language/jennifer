# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# docblock_test.j - white-box tests for docblock.j. Run with:
#
#     jennifer test modules/docblock_test.j
#
# The overlay splices docblock.j in first, so these tests reach both its public
# surface (parse) and its private helpers (declNames, cleanLine) by bare
# identifier. docblock.j already `use`s regex / strings / lists, so the overlay
# adds testing.
use task;
use testing;
use time;

# --- private helpers --------------------------------------------------------

func testDeclNames() {
    def names as list of string init declNames("a as int, b as string");
    testing.assertEqual(len($names), 2);
    testing.assertEqual($names[0], "a");
    testing.assertEqual($names[1], "b");
    testing.assertEqual(len(declNames("")), 0);
}

func testCleanLine() {
    testing.assertEqual(cleanLine(" * hello "), "hello");
    testing.assertEqual(cleanLine("plain"), "plain");
}

# --- constructs -------------------------------------------------------------

func testModulePreamble() {
    def doc as FileDoc init parse("/**\n * The greet lib.\n * @module greet\n * @author edv\n" +
        " * @version 2.0\n */\nuse io;");
    testing.assertEqual($doc.module.summary, "The greet lib.");
    testing.assertEqual($doc.module.author, "edv");
    testing.assertEqual($doc.module.version, "2.0");
    testing.assertEqual($doc.module.deprecated, "");
}

# A module-level @deprecated is kept on the preamble, with its reason (or the
# bare marker "deprecated" when it gives none).
func testModuleDeprecated() {
    def doc as FileDoc init parse("/**\n * Old lib.\n * @module old\n * @deprecated use the " +
        "@jennifer/old deck\n */\nuse io;");
    testing.assertEqual($doc.module.deprecated, "use the @jennifer/old deck");
    $doc = parse("/**\n * Old lib.\n * @module old\n * @deprecated\n */\nuse io;");
    testing.assertEqual($doc.module.deprecated, "deprecated");
}

# A preamble's @note (M32.14) keeps its continuation lines; a file without one
# has an empty note.
func testModuleNote() {
    def doc as FileDoc init parse("/**\n * Lib.\n * @module lib\n * @note Strict: `x` throws,\n" +
        " *   never clamps.\n * @author edv\n */\nuse io;");
    testing.assertEqual($doc.module.note, "Strict: `x` throws, never clamps.");
    testing.assertEqual($doc.module.author, "edv");
    testing.assertEqual(len($doc.diagnostics), 0);
    $doc = parse("/**\n * Lib.\n * @module lib\n */\nuse io;");
    testing.assertEqual($doc.module.note, "");
}

# A @note outside the preamble is a diagnostic; the construct is still read.
func testNoteOutsidePreambleWarns() {
    def doc as FileDoc init parse("/**\n * F.\n * @note misplaced\n */\nexport func f() \{ \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual(len($doc.diagnostics), 1);
    testing.assertContains($doc.diagnostics[0].message, "@note");
    testing.assertEqual($doc.module.note, "");
}

# A wrapped @param / @return description (continuation lines) is captured, not
# truncated to its first line.
func testParamContinuationLines() {
    def doc as FileDoc init parse("/**\n * F.\n * @param name \{string\} who to greet,\n" +
        " * spanning two lines\n * @return \{string\} the greeting\n * also wrapped\n */\n" +
        "export func f(name as string) \{ return \"x\"; \}");
    def fn as FuncDoc init $doc.funcs[0];
    testing.assertEqual($fn.params[0].name, "name");
    testing.assertContains($fn.params[0].description, "spanning two lines");
    testing.assertContains($fn.returns.description, "also wrapped");
}

func testExportedFuncWithParams() {
    def doc as FileDoc init parse("/**\n * Greet.\n * @param name \{string\} who\n" +
        " * @return \{string\} greeting\n */\nexport func greet(name as string) \{ " +
        "return \"x\"; \}");
    testing.assertEqual(len($doc.funcs), 1);
    def f as FuncDoc init $doc.funcs[0];
    testing.assertEqual($f.name, "greet");
    testing.assertTrue($f.exported);
    testing.assertEqual($f.summary, "Greet.");
    testing.assertEqual(len($f.params), 1);
    testing.assertEqual($f.params[0].name, "name");
    testing.assertEqual($f.params[0].type, "string");
    testing.assertEqual($f.returns.type, "string");
    testing.assertEqual(len($doc.diagnostics), 0);
}

func testPrivateFuncNotExported() {
    def doc as FileDoc init parse("/** helper */\nfunc helper() \{ return; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertFalse($doc.funcs[0].exported);
}

func testStructFields() {
    def doc as FileDoc init parse("/**\n * A point.\n * @field x \{int\} the x\n" +
        " * @field y \{int\} the y\n */\nexport def struct Point \{ x as int, y as int \};");
    testing.assertEqual(len($doc.structs), 1);
    def s as StructDoc init $doc.structs[0];
    testing.assertEqual($s.name, "Point");
    testing.assertTrue($s.exported);
    testing.assertEqual(len($s.fields), 2);
    testing.assertEqual($s.fields[1].name, "y");
    testing.assertEqual($s.fields[1].type, "int");
}

# A struct whose fields run past the 4096-byte window after its doc comment
# is read whole: every documented field is declared, none is reported.
func testStructPastTheWindow() {
    def tags as list of string init [];
    def decls as list of string init [];
    for (def i in 0..300) {
        $tags[] = " * @field field{$i} \{int\} field {$i}";
        $decls[] = "    field{$i} as int";
    }
    def doc as FileDoc init parse("/**\n * Big.\n" + strings.join($tags, "\n") +
        "\n */\nexport def struct Big \{\n" + strings.join($decls, ",\n") + "\n\};");
    testing.assertEqual(len($doc.structs), 1);
    testing.assertEqual(len($doc.structs[0].fields), 300);
    testing.assertEqual(len($doc.diagnostics), 0);
}

# A field's declared default is read from the declaration; a default holding
# commas, brackets, braces and a `}` in a string does not end the field list.
func testStructFieldDefaults() {
    def src as string init '/**
 * Options.
 * @field sep {string} the separator
 * @field tags {list of string} the tags
 * @field inner {Inner} nested
 * @field level {int} the level
 * @field plain {bool} no default
 */
export def struct Opts {
    sep as string init ",",   # a comma
    tags as list of string init ["a", "b"],
    inner as Inner init Inner{name: "}"},
    level as int
        init 6,
    plain as bool
};';
    def doc as FileDoc init parse($src);
    testing.assertEqual(len($doc.diagnostics), 0);
    def f as list of ParamDoc init $doc.structs[0].fields;
    testing.assertEqual(len($f), 5);
    testing.assertEqual($f[0].default, '","');
    testing.assertEqual($f[1].default, '["a", "b"]');
    testing.assertEqual($f[2].default, 'Inner{name: "}"}');
    testing.assertEqual($f[3].default, "6");
    testing.assertEqual($f[4].default, "");
}

func testConst() {
    def doc as FileDoc init parse("/** max retries */\ndef const MAX_RETRIES as int init 5;");
    testing.assertEqual(len($doc.consts), 1);
    testing.assertEqual($doc.consts[0].name, "MAX_RETRIES");
    testing.assertEqual($doc.consts[0].type, "int");
    testing.assertFalse($doc.consts[0].exported);
}

# An enum (sum type) is a documentable construct: its doc parses to an EnumDoc,
# no orphaned-comment diagnostic, and payload-carrying variants are fine (only
# the name is read).
func testEnumRecognized() {
    def doc as FileDoc init parse("/**\n * A shape.\n * A longer note.\n */\n" +
        "export def enum Shape \{ Circle\{r as int\}, Square, Empty \};");
    testing.assertEqual(len($doc.enums), 1);
    testing.assertEqual(len($doc.diagnostics), 0);
    def e as EnumDoc init $doc.enums[0];
    testing.assertEqual($e.name, "Shape");
    testing.assertTrue($e.exported);
    # No blank line separates the two lines, so they are one paragraph (the summary).
    testing.assertEqual($e.summary, "A shape. A longer note.");
}

# A private enum is recognized too, and marked unexported.
func testEnumUnexported() {
    def doc as FileDoc init parse("/** private tag */\ndef enum Tag \{ A, B \};");
    testing.assertEqual(len($doc.enums), 1);
    testing.assertFalse($doc.enums[0].exported);
}

# An enum documents its variants in prose, so a stray @field / @return usually
# means a struct's doc drifted onto the enum below it - flagged as a diagnostic.
func testEnumWithFieldTagsWarns() {
    def doc as FileDoc init parse("/**\n * Mislabelled.\n * @field x \{int\} a field\n */\n" +
        "export def enum Bad \{ A, B \};");
    testing.assertEqual(len($doc.enums), 1);
    testing.assertEqual(len($doc.diagnostics), 1);
    testing.assertTrue(strings.contains($doc.diagnostics[0].message, "mis-attached"));
}

# --- digit-inclusive identifiers --------------------------------------------

# A func name with an interior/trailing digit (uuid.v4-style) parses.
func testFuncNameWithDigit() {
    def doc as FileDoc init parse("/**\n * Make a v4 UUID.\n * @return \{string\} the uuid\n */\n" +
        "export func v4() \{ return \"x\"; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].name, "v4");
    testing.assertTrue($doc.funcs[0].exported);
}

# A @param name with a trailing digit binds to a real parameter (no diagnostic).
func testParamNameWithDigit() {
    def doc as FileDoc init parse("/**\n * F.\n * @param x2 \{int\} second x\n */\n" +
        "func f(x2 as int) \{ return; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].params[0].name, "x2");
    testing.assertEqual($doc.funcs[0].params[0].type, "int");
    testing.assertEqual(len($doc.diagnostics), 0);
}

# A struct field name with a trailing digit (md5) parses and matches (no diag).
func testStructFieldWithDigit() {
    def doc as FileDoc init parse("/**\n * Hashes.\n * @field md5 \{string\} the md5 hex\n */\n" +
        "export def struct Hashes \{ md5 as string \};");
    testing.assertEqual(len($doc.structs), 1);
    testing.assertEqual($doc.structs[0].fields[0].name, "md5");
    testing.assertEqual(len($doc.diagnostics), 0);
}

# A constant name with an in-chunk digit (SHA256) parses.
func testConstNameWithDigit() {
    def doc as FileDoc init parse("/** sha256 block size */\ndef const SHA256 as int init 64;");
    testing.assertEqual(len($doc.consts), 1);
    testing.assertEqual($doc.consts[0].name, "SHA256");
    testing.assertEqual($doc.consts[0].type, "int");
}

# A multi-chunk constant with a digit chunk (SCRAM_SHA256) parses.
func testConstNameMultiChunkDigit() {
    def doc as FileDoc init parse("/** scram mechanism */\nexport def const SCRAM_SHA256 as " +
        "string init \"x\";");
    testing.assertEqual(len($doc.consts), 1);
    testing.assertEqual($doc.consts[0].name, "SCRAM_SHA256");
    testing.assertTrue($doc.consts[0].exported);
}

# A digit-initial @param name is not a legal identifier: parseParam falls back
# to firstWord (no {type} capture), so the type stays empty.
func testDigitInitialParamNotIdent() {
    def p as ParamDoc init parseParam('2x {int} bogus');
    testing.assertEqual($p.type, "");
}

# --- diagnostics ------------------------------------------------------------

func testBadParamDiagnostic() {
    def doc as FileDoc init parse("/**\n * F.\n * @param bogus \{int\} nope\n */\n" +
        "func f(real as int) \{ return; \}");
    # bogus is not a parameter -> one diag; real is undocumented -> one diag
    testing.assertEqual(len($doc.diagnostics), 2);
}

func testOptionalParam() {
    def doc as FileDoc init parse("/**\n * F.\n * @param x \{int\} x\n" +
        " * @param o? \{O\} options\n */\n" +
        "func f(x as int, o? as O) \{ return; \}");
    testing.assertEqual(len($doc.diagnostics), 0);
    testing.assertEqual($doc.funcs[0].params[1].name, "o");
    testing.assertTrue($doc.funcs[0].params[1].optional);
    testing.assertFalse($doc.funcs[0].params[0].optional);
}

func testVariadicParam() {
    def doc as FileDoc init parse("/**\n * F.\n * @param x \{int\} x\n" +
        " * @param ...xs \{list of int\} the rest\n */\n" +
        "func f(x as int, ...xs as list of int) \{ return; \}");
    testing.assertEqual(len($doc.diagnostics), 0);
    testing.assertEqual($doc.funcs[0].params[1].name, "xs");
    testing.assertEqual($doc.funcs[0].params[1].type, "list of int");
    testing.assertTrue($doc.funcs[0].params[1].variadic);
    testing.assertFalse($doc.funcs[0].params[0].variadic);
    def untagged as FileDoc init parse("/**\n * F.\n * @param xs \{list of int\} x\n */\n" +
        "func f(...xs as list of int) \{ return; \}");
    testing.assertEqual(len($untagged.diagnostics), 1);
    testing.assertContains(
        $untagged.diagnostics[0].message,
        "tagged required but declared variadic");
}

func testOptionalParamMismatch() {
    def untagged as FileDoc init parse("/**\n * F.\n * @param o \{O\} options\n */\n" +
        "func f(o? as O) \{ return; \}");
    testing.assertEqual(len($untagged.diagnostics), 1);
    testing.assertContains(
        $untagged.diagnostics[0].message,
        "tagged required but declared optional");
    def tagged as FileDoc init parse("/**\n * F.\n * @param o? \{O\} options\n */\n" +
        "func f(o as O) \{ return; \}");
    testing.assertEqual(len($tagged.diagnostics), 1);
    testing.assertContains($tagged.diagnostics[0].message, "tagged optional but declared required");
}

func testUndocumentedParamDiagnostic() {
    def doc as FileDoc init parse("/** F */\nfunc f(x as int) \{ return; \}");
    testing.assertEqual(len($doc.diagnostics), 1);
    testing.assertContains($doc.diagnostics[0].message, "has no @param");
}

# M30.21: a declared return type is the documented one, and a `func(...)`
# signature parameter keeps its commas to itself.
func testDeclaredReturnType() {
    def doc as FileDoc init parse(
        "/**\n * F\n * @param g \{func(int, string) as bool\} guard\n * @param n \{int\} n\n" +
            " * @return \{string\} the text\n */\nexport func f(g as func(int, string) as bool, " +
            "n as int) as list of string \{ return []; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].returns.type, "list of string");
    testing.assertEqual($doc.funcs[0].returns.description, "the text");
    testing.assertEqual(len($doc.diagnostics), 0);
}

func testOrphanReported() {
    def doc as FileDoc init parse("/** orphan */\n");
    testing.assertEqual(len($doc.diagnostics), 1);
    testing.assertContains($doc.diagnostics[0].message, "orphaned");
}

# --- scanner edge cases -----------------------------------------------------

func testDocStartInStringIgnored() {
    def doc as FileDoc init parse("/** real */\nexport func f() \{ return \"/** fake */\"; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].summary, "real");
    testing.assertEqual(len($doc.diagnostics), 0);
}

func testNestedBlockCommentInBody() {
    def doc as FileDoc init parse("/**\n * summary\n * nested /* c */ inside\n */\n" +
        "export func g() \{ return; \}");
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].name, "g");
    testing.assertEqual($doc.funcs[0].summary, "summary nested /* c */ inside");
}

func testPlainBlockCommentInvisible() {
    def doc as FileDoc init parse("/* just a plain comment */\nfunc h() \{ return; \}");
    # a plain /* */ is not a doc comment: no docs, so h is undocumented (absent)
    testing.assertEqual(len($doc.funcs), 0);
    testing.assertEqual(len($doc.diagnostics), 0);
}

# The summary is the first paragraph: a wrapped opening sentence stays whole (not
# split at the source line break), and a blank line separates it from the description.
func testSummaryIsFirstParagraph() {
    def doc as FileDoc init parse("/**\n * A wrapped opening sentence that runs\n" +
        " * across two source lines.\n *\n * A second paragraph of detail.\n * @module m\n */");
    testing.assertEqual(
        $doc.module.summary,
        "A wrapped opening sentence that runs across two source lines.");
    testing.assertEqual($doc.module.description, "A second paragraph of detail.");
}

# A raw '...' string is literal: a trailing backslash does not escape its
# closing quote, so the doc comment after it is still found.
func testRawStringBackslashDoesNotHideDocs() {
    # A raw string cannot hold a quote, so the Jennifer source line holding the
    # raw literal is built with a cooked string.
    def line1 as string init "def const ROOT as string init 'C:" + "\\" + "';\n";
    def src as string init $line1 + '/**
 * Add.
 */
export func add() {
    return 1;
}
';
    def doc as FileDoc init parse($src);
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual($doc.funcs[0].name, "add");
}

# An escaped quote in a string inside an interpolation slot does not end the
# outer string, so the doc comments after it are still found.
func testInterpolationSlotWithEscapedQuote() {
    def src as string init 'def s as string init "n={strings.count("a\"b", "\"")}";

/**
 * Adds.
 * @param a {int} first
 * @return {int} sum
 */
func add(a as int) as int {
    return $a;
}

/**
 * Says.
 */
func say() as string {
    return "{"}" + "x"}{len("\\")}";
}

/**
 * Last.
 */
func last() as int {
    return 1;
}
';
    def doc as FileDoc init parse($src);
    testing.assertEqual(len($doc.funcs), 3);
    testing.assertEqual($doc.funcs[0].name, "add");
    testing.assertEqual($doc.funcs[2].name, "last");
    testing.assertEqual(len($doc.diagnostics), 0);
}

# A `#` comment in a struct's field list (or a parameter list) is not a field:
# no false diagnostic, and the field after it is still seen.
func testCommentsInFieldListSkipped() {
    def src as string init '/**
 * A point.
 * @field x {int} the x
 * @field y {int} the y
 */
def struct Point {
    x as int, # the x, see y
    /* the y, see x */ y as int
};

/**
 * Adds.
 * @param a {int} first
 * @param b {int} second
 */
func add(
    a as int, # first, then b
    b as int) as int {
    return $a + $b;
}
';
    def doc as FileDoc init parse($src);
    testing.assertEqual(len($doc.structs), 1);
    testing.assertEqual(len($doc.funcs), 1);
    testing.assertEqual(len($doc.diagnostics), 0);
}

# scanBestOf is the fastest of three scans of `src`, in milliseconds; with
# `own` false it walks the source's lines instead (the yardstick).
func scanBestOf(src as string, own as bool) as int {
    def best as int init -1;
    for (def r in 0..3) {
        def t0 as time.Time init time.now();
        if ($own) {
            scanDocs($src);
        } else {
            def k as int init 0;
            for (def line in strings.split($src, "\n")) {
                if (len($line) > 0) {
                    $k = $k + 1;
                }
            }
        }
        def ms as int init time.milliseconds(time.sub(time.now(), $t0));
        if ($best < 0 or $ms < $best) {
            $best = $ms;
        }
    }
    return $best;
}

# scanDocs jumps between delimiters rather than visiting every byte: on long
# lines of plain code it costs less than a walk over the lines.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a per-byte scan fails all three.
func testScanDocsSkipsPlainCode() {
    def lines as list of string init ["/**\n * A.\n */\nfunc a() as int \{\n    return 1;\n\}"];
    def code as string init "def x as int init " + strings.replicate("1 + ", 50) + "1;";
    for (def i in 0..3000) {
        $lines[] = $code;
    }
    def src as string init strings.join($lines, "\n");
    testing.assertEqual(len(scanDocs($src)), 1);
    def tries as list of string init [];
    while (len($tries) < 3) {
        def own as int init scanBestOf($src, true);
        def walk as int init scanBestOf($src, false);
        if ($own < 10 * ($walk + 2)) {
            break;
        }
        $tries[] = "scan {$own} ms, line walk {$walk} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

func testConstTypeWithDigitOrSignature() {
    def fd as FileDoc init parse(
        "/** A. */\nexport def const X as p2.T init p2.v;\n" +
            "/** B. */\ndef const F as func(int, string) as bool init f;\n");
    testing.assertEqual(len($fd.consts), 2);
    testing.assertEqual($fd.consts[0].type, "p2.T");
    testing.assertEqual($fd.consts[1].type, "func(int, string) as bool");
    testing.assertEqual(len($fd.diagnostics), 0);
}

func testWrappedTagsAndUntypedParam() {
    def fd as FileDoc init parse(
        "/**\n * Sum.\n * @param a no type\n *   given\n * @since 1.0,\n *   as a preview\n" +
            " * @deprecated use other\n *   instead, removed in 9\n */\n" +
            "export func f(a as int) as int \{\n\}\n");
    testing.assertEqual($fd.funcs[0].deprecated, "use other instead, removed in 9");
    testing.assertEqual($fd.funcs[0].since, "1.0, as a preview");
    testing.assertEqual($fd.funcs[0].params[0].name, "a");
    testing.assertEqual($fd.funcs[0].params[0].type, "");
    testing.assertEqual($fd.funcs[0].params[0].description, "no type given");
}

# A struct longer than the window is read whole, multi-byte text included.
func testStructFarPastTheWindow() {
    def decl as list of string init [];
    for (def i in 0..2000) {
        $decl[] = "    # é€\n    f{$i} as int";
    }
    def fd as FileDoc init parse(
        "/** S. */\ndef struct A \{\n" + strings.join($decl, ",\n") + "\n\};\n" +
            "/** T. */\ndef struct B \{ x as int \};\n");
    testing.assertEqual(len($fd.structs), 2);
    testing.assertEqual(len($fd.diagnostics), 2001); # each field has no @field
}

# The work for many structs grows with the source, not with its square; the
# allocation budget counts it without a clock.
func manyStructs(tail as string) as int {
    task.setAllocBudget(400000000);
    def one as string init "/** S. */\ndef struct A \{\n    x as int\n" + $tail +
        strings.replicate("# pad\n", 20);
    return len(parse(strings.replicate($one, 600)).structs);
}
func testManyStructsLinear() {
    for (def tail in ['};' + "\n", ""]) { # closed, and never closed
        def t as task of int init spawn {
            return manyStructs($tail);
        };
        testing.assertEqual(task.wait($t), 600);
    }
}

func testGenericFunction() {
    def d as FileDoc init parse("/**\n * Larger.\n * @param a \{T\} one\n * @param b \{T\} two\n */\n" +
        "export func maxOf[T ordered, U](a as T, b as func(T, U) as T) as T \{\n\}\n");
    testing.assertEqual(len($d.funcs), 1);
    testing.assertEqual($d.funcs[0].name, "maxOf");
    testing.assertEqual($d.funcs[0].typeParams, ["T ordered", "U"]);
    testing.assertEqual($d.funcs[0].returns.type, "T");
    testing.assertEqual(len($d.diagnostics), 0);
    def plain as FileDoc init parse("/** P. */\nfunc p() \{\n\}\n");
    testing.assertEqual(len($plain.funcs[0].typeParams), 0);
}

# A struct whose closing brace is missing is reported and read up to the next
# declaration, which is read on its own.
func testStructNotClosed() {
    def d as FileDoc init parse(
        "/**\n * S.\n * @field a \{int\} x\n */\ndef struct S \{\n    a as int, # one\n" +
            "/**\n * T.\n * @field b \{int\} x\n */\nexport def struct T \{\n    b as int init 1\n\};\n");
    testing.assertEqual(len($d.structs), 2);
    testing.assertEqual($d.structs[1].fields[0].default, "1");
    testing.assertEqual(len($d.diagnostics), 1);
    testing.assertContains($d.diagnostics[0].message, "struct S has no closing brace");
    # Without another declaration it is the end of the source.
    def last as FileDoc init parse("/** S. */\ndef struct S \{ a as int init [1, 2");
    testing.assertContains($last.diagnostics[0].message, "struct S has no closing brace");
    # A field may be named after a word like `def`, or hold a function literal.
    def ok as FileDoc init parse(
        "/**\n * S.\n * @field defs \{int\} x\n * @field f \{func()\} y\n */\ndef struct S \{\n" +
            "    defs as int, f as func() init func() \{ def x as int init 1; \}\n\};\n");
    testing.assertEqual(len($ok.diagnostics), 0);
}

func testStructBodyIsBounded() {
    def fields as string init strings.replicate("    # pad\n", 10000);
    def d as FileDoc init parse("/** S. */\ndef struct S \{\n" + $fields + "    a as int\n\};\n");
    testing.assertEqual(len($d.structs), 1);
    testing.assertEqual(len($d.diagnostics), 1);
    testing.assertContains($d.diagnostics[0].message, "within 65536 bytes");
}

# Structs opened inside one another, and one struct of many fields.
func nestedStructs() as int {
    task.setAllocBudget(400000000);
    def open as string init "/** S. */\nexport def struct S \{\n    a as int,\n";
    return len(parse(strings.replicate($open, 500) + strings.replicate("\}\n", 500)).structs);
}
func testNestedStructsLinear() {
    def t as task of int init spawn {
        return nestedStructs();
    };
    testing.assertEqual(task.wait($t), 500);
}

func testManyFields() {
    def tags as list of string init [];
    def decl as list of string init [];
    for (def i in 0..1500) {
        $tags[] = " * @field f{$i} \{int\} x\n";
        $decl[] = "    f{$i} as int init {$i},\n";
    }
    def d as FileDoc init parse(
        "/**\n * S.\n" + strings.join($tags, "") + " */\ndef struct S \{\n" +
            strings.join($decl, "") + "\};\n");
    testing.assertEqual(len($d.diagnostics), 0);
    testing.assertEqual($d.structs[0].fields[1499].default, "1499");
}
