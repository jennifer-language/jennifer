# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# rst_test.j - white-box tests for rst.j. Run with:
#
#     jennifer test modules/rst_test.j
#
# The overlay splices rst.j (and its included rst_inline.inc.j) in front of this
# file, so the tests reach private helpers (normalize, titleAt, scanEnum,
# inlineNodes, ...) by bare identifier, next to the exported surface. Most
# cases compare the rendered HTML, which pins both the tree and its lowering.
use testing;
use meta;
use time;
use math;
use os;

func h(src as string) {
    return toHtml($src);
}

func diagsOf(src as string) {
    def out as list of string init [];
    for (def d in check($src)) {
        $out[] = "{$d.severity} {$d.line}: {$d.message}";
    }
    return $out;
}

# --- normalisation ---

func testNormalizeLineEndingsTabsAndTrailingSpace() {
    def lines as list of string init normalize("﻿a\r\nb\rc  \n\tx\n  \t");
    testing.assertEqual($lines, ["a", "b", "c", "        x", ""]);
}

func testNormalizeTabStops() {
    testing.assertEqual(expandTabs("ab\tc"), "ab      c");
}

# --- sections ---

func testSectionLevelsFollowStyleOrder() {
    def src as string init "One\n===\n\na\n\nTwo\n---\n\nb\n\nThree\n=====\n\nc\n";
    testing.assertEqual(
        h($src),
        "<h1 id=\"one\">One</h1><p>a</p><h2 id=\"two\">Two</h2><p>b</p>" +
            "<h1 id=\"three\">Three</h1><p>c</p>");
}

func testOverlineIsADistinctStyle() {
    def src as string init "===\nA\n===\n\nx\n\nB\n===\n\ny\n\nC\n===\n\nz\n";
    testing.assertEqual(
        h($src),
        "<h1 id=\"a\" class=\"title\">A</h1><p>x</p><h2 id=\"b\">B</h2><p>y</p>" +
            "<h2 id=\"c\">C</h2>" +
            "<p>z</p>");
}

func testLoneTitleAndSubtitleArePromoted() {
    def src as string init "=====\nTitle\n=====\n\nSub\n---\n\nSection\n=======\n\ntext\n";
    testing.assertEqual(
        h($src),
        "<h1 id=\"title\" class=\"title\">Title</h1><p id=\"sub\" class=\"subtitle\">Sub</p>" +
            "<h2 id=\"section\">Section</h2><p>text</p>");
    testing.assertEqual(title(parse($src)), "Title");
}

func testTitleNotPromotedWhenNotAlone() {
    def doc as doctree.Node init parse("A\n=\n\nx\n\nB\n=\n\ny\n");
    testing.assertEqual(title($doc), "");
    testing.assertEqual($doc.children[0].level, 1);
    testing.assertEqual($doc.children[2].level, 1);
}

func testNoTitlePromotionOption() {
    def opts as Options init defaultOptions();
    $opts.noTitlePromotion = true;
    testing.assertEqual(
        toHtml("Title\n=====\n\nSub\n---\n", $opts),
        "<h1 id=\"title\">Title</h1><h2 id=\"sub\">Sub</h2>");
}

func testInitialHeadingLevel() {
    def opts as Options init defaultOptions();
    $opts.initialHeadingLevel = 3;
    $opts.noTitlePromotion = true;
    testing.assertEqual(toHtml("A\n=\n\nB\n-\n", $opts), "<h3 id=\"a\">A</h3><h4 id=\"b\">B</h4>");
}

func toHtmlAtLevel(level as int) {
    def opts as Options init defaultOptions();
    $opts.initialHeadingLevel = $level;
    toHtml("A\n=\n", $opts);
}

# initialHeadingLevel defaults to 1; 0, a negative level and one past 6 are
# refused.
func testInitialHeadingLevelChecked() {
    testing.assertEqual(defaultOptions().initialHeadingLevel, 1);
    for (def l in [0, -1, 7]) {
        testing.assertThrowsArgs("toHtmlAtLevel", [$l], "rst");
    }
}

func testHeadingLevelsCapAtSix() {
    # Eight levels: after the title and subtitle are promoted, the last one
    # still lands at level 7 and is capped.
    def src as string init "a\n=\n\nb\n-\n\nc\n~\n\nd\n^\n\ne\n+\n\nf\n*\n\ng\n#\n\nh\n:\n";
    def opts as Options init defaultOptions();
    $opts.noTitlePromotion = true;
    def doc as doctree.Node init parse($src, $opts);
    testing.assertEqual($doc.children[6].level, 6);
    testing.assertContains(strings.join(diagsOf($src), "\n"), "deeper than 6");
}

func testDuplicateSectionIdsAreNumbered() {
    def doc as doctree.Node init parse("Intro\n=====\n\nIntro\n=====\n");
    testing.assertEqual($doc.children[0].attrs["id"], "intro");
    testing.assertEqual($doc.children[1].attrs["id"], "intro-2");
}

func testSlugOf() {
    testing.assertEqual(slugOf("Hello, World!"), "hello-world");
    testing.assertEqual(slugOf("1. Getting started"), "getting-started");
    testing.assertEqual(slugOf("???"), "section");
}

func testShortUnderline() {
    # Under 4 characters and shorter than the title: ordinary text.
    testing.assertEqual(h("Long title\n--\n"), "<p>Long title --</p>");
    # 4 or more: still a title, with a warning.
    def src as string init "Long title\n----\n";
    testing.assertEqual(h($src), "<h1 id=\"long-title\" class=\"title\">Long title</h1>");
    testing.assertEqual(diagsOf($src), ["warning 1: Title underline too short."]);
}

func testInconsistentTitleLevel() {
    def src as string init "A\n=\n\nB\n-\n\nC\n~\n\nD\n=\n\nE\n~\n";
    testing.assertEqual(diagsOf($src), ["error 13: Title level inconsistent."]);
}

func testSectionInsideQuoteIsReported() {
    def src as string init "para\n\n  Title\n  =====\n";
    testing.assertEqual(h($src), "<p>para</p>");
    testing.assertEqual(diagsOf($src), ["error 3: Unexpected section title."]);
}

func testTransition() {
    testing.assertEqual(h("a\n\n----\n\nb\n"), "<p>a</p><hr><p>b</p>");
}

# --- paragraphs and literal blocks ---

func testParagraphLinesJoin() {
    testing.assertEqual(h("one\ntwo\n\nthree\n"), "<p>one two</p><p>three</p>");
}

func testHtmlInTextIsEscaped() {
    testing.assertEqual(
        h("<script>x</script> & y\n"),
        "<p>&lt;script&gt;x&lt;/script&gt; &amp; y</p>");
}

func testLiteralBlockMarkerForms() {
    testing.assertEqual(
        h("Code::\n\n    x = 1\n      y\n"),
        "<p>Code:</p><pre class=\"literal-block\"><code>x = 1\n  y</code></pre>");
    testing.assertEqual(
        h("Code ::\n\n    x\n"),
        "<p>Code</p><pre class=\"literal-block\"><code>x</code></pre>");
    testing.assertEqual(h("::\n\n    x\n"), "<pre class=\"literal-block\"><code>x</code></pre>");
}

func testLiteralBlockKeepsMarkupAndBlankLines() {
    testing.assertEqual(
        h("a::\n\n    *not em*\n\n    <b>\n\nafter\n"),
        "<p>a:</p><pre class=\"literal-block\"><code>*not em*\n\n&lt;b&gt;</code></pre>" +
            "<p>after</p>");
}

func testQuotedLiteralBlock() {
    testing.assertEqual(
        h("Mail::\n\n> quoted\n> lines\n\nend\n"),
        "<p>Mail:</p><pre class=\"literal-block\"><code>&gt; quoted\n&gt; lines</code></pre>" +
            "<p>end</p>");
}

func testLiteralBlockMissing() {
    def src as string init "a::\n\nb\n";
    testing.assertEqual(h($src), "<p>a:</p><p>b</p>");
    testing.assertEqual(diagsOf($src), ["warning 3: Literal block expected; none found."]);
}

func testUnexpectedIndentation() {
    def src as string init "one\ntwo\n  three\n";
    testing.assertEqual(h($src), "<p>one two</p><blockquote><p>three</p></blockquote>");
    testing.assertContains(strings.join(diagsOf($src), "\n"), "error 3: Unexpected indentation.");
}

func testDoctestBlock() {
    testing.assertEqual(
        h(">>> 1 + 1\n2\n\nafter\n"),
        "<pre class=\"doctest-block\"><code class=\"language-pycon\">&gt;&gt;&gt; 1 + 1\n2" +
            "</code></pre>" +
            "<p>after</p>");
}

# --- block quotes ---

func testBlockQuoteNests() {
    testing.assertEqual(
        h("a\n\n  q1\n\n    q2\n"),
        "<p>a</p><blockquote><p>q1</p><blockquote><p>q2</p></blockquote></blockquote>");
}

func testBlockQuoteAttribution() {
    testing.assertEqual(
        h("  Wise words.\n\n  -- Somebody *famous*\n"),
        "<blockquote><p>Wise words.</p><p class=\"attribution\">—Somebody <em>famous</em></p>" +
            "</blockquote>");
}

func testAttributionSplitsQuotes() {
    def doc as doctree.Node init parse("  one\n\n  -- A\n\n  two\n\n  --- B\n");
    testing.assertEqual(len($doc.children), 2);
    testing.assertEqual(doctree.text($doc.children[1]), "two—B");
}

func testFourDashesIsNotAttribution() {
    testing.assertEqual(h("  a\n\n  ---- b\n"), "<blockquote><p>a</p><p>---- b</p></blockquote>");
}

# --- bullet lists ---

func testBulletListSimple() {
    testing.assertEqual(h("- a\n- b\n"), "<ul><li>a</li><li>b</li></ul>");
    testing.assertEqual(h("* a\n\n* b\n"), "<ul><li>a</li><li>b</li></ul>");
}

func testBulletListNestedAndContinued() {
    testing.assertEqual(
        h("- a\n  more\n\n  - b\n- c\n"),
        "<ul><li>a more<ul><li>b</li></ul></li><li>c</li></ul>");
}

func testBulletListItemWithBlocks() {
    testing.assertEqual(
        h("- para one\n\n  para two\n- x\n"),
        "<ul><li><p>para one</p><p>para two</p></li><li><p>x</p></li></ul>");
}

func testDifferentBulletStartsNewList() {
    def doc as doctree.Node init parse("- a\n\n+ b\n");
    testing.assertEqual(len($doc.children), 2);
}

func testBulletListEndsWithoutBlank() {
    def src as string init "- a\nb\n";
    testing.assertEqual(h($src), "<ul><li>a</li></ul><p>b</p>");
    testing.assertEqual(
        diagsOf($src),
        ["warning 2: Bullet list ends without a blank line; unexpected unindent."]);
}

func testBulletWithEmptyFirstLine() {
    testing.assertEqual(h("-\n  text\n"), "<ul><li>text</li></ul>");
}

func testDashWordIsNotBullet() {
    testing.assertEqual(h("-not a list\n"), "<p>-not a list</p>");
}

# --- enumerated lists ---

func testEnumeratedArabic() {
    testing.assertEqual(h("1. a\n2. b\n"), "<ol><li>a</li><li>b</li></ol>");
}

func testEnumeratedFormatsAndSequences() {
    testing.assertEqual(h("(a) x\n(b) y\n"), "<ol type=\"a\"><li>x</li><li>y</li></ol>");
    testing.assertEqual(h("A) x\nB) y\n"), "<ol type=\"A\"><li>x</li><li>y</li></ol>");
    testing.assertEqual(
        h("i. x\nii. y\niii. z\n"),
        "<ol type=\"i\"><li>x</li><li>y</li><li>z</li></ol>");
    testing.assertEqual(h("IV. x\nV. y\n"), "<ol start=\"4\" type=\"I\"><li>x</li><li>y</li></ol>");
}

func testEnumeratedStartValue() {
    testing.assertEqual(h("3. c\n4. d\n"), "<ol start=\"3\"><li>c</li><li>d</li></ol>");
}

func testAutoEnumerated() {
    testing.assertEqual(h("#. a\n#. b\n"), "<ol><li>a</li><li>b</li></ol>");
    testing.assertEqual(h("a. x\n#. y\n"), "<ol type=\"a\"><li>x</li><li>y</li></ol>");
}

func testEnumeratedSequenceBreak() {
    # "3." does not follow "1.", so the first line is not a list item either:
    # docutils reads both lines as one paragraph.
    testing.assertEqual(h("1. a\n3. b\n"), "<p>1. a 3. b</p>");
    # With a blank line between, they are two one-item lists.
    def doc as doctree.Node init parse("1. a\n\n3. b\n");
    testing.assertEqual(len($doc.children), 2);
    testing.assertEqual($doc.children[1].attrs["start"], "3");
}

func testEnumeratorNeedsValidSecondLine() {
    # A sentence starting with an initial is a paragraph, not a list.
    testing.assertEqual(
        h("A. Einstein was a really\nsmart dude.\n"),
        "<p>A. Einstein was a really smart dude.</p>");
}

func testEnumSequenceRules() {
    testing.assertEqual(enumSequence("i", ""), "lowerroman");
    testing.assertEqual(enumSequence("v", ""), "loweralpha");
    testing.assertEqual(enumSequence("v", "lowerroman"), "lowerroman");
    testing.assertEqual(enumSequence("ii", ""), "lowerroman");
    testing.assertEqual(enumSequence("12", ""), "arabic");
    testing.assertEqual(enumOrdinal("lowerroman", "xiv"), 14);
    testing.assertEqual(enumOrdinal("upperroman", "IIII"), -1);
    testing.assertEqual(enumText(4, "upperroman", "parens"), "(IV)");
}

# --- definition, field and option lists ---

func testDefinitionList() {
    testing.assertEqual(
        h("term\n    def one\n\nother\n    def two\n"),
        "<dl><dt>term</dt><dd>def one</dd><dt>other</dt><dd>def two</dd></dl>");
}

func testDefinitionListClassifiers() {
    testing.assertEqual(
        h("name : str : opt\n    the name\n"),
        "<dl><dt>name<span class=\"classifier-delimiter\">:</span> " +
            "<span class=\"classifier\">str</span><span class=\"classifier-delimiter\">:</span> " +
            "<span class=\"classifier\">opt</span></dt>" +
            "<dd>the name</dd></dl>");
}

func testDefinitionWithBlocksIsNotCompacted() {
    testing.assertEqual(
        h("t\n    p1\n\n    p2\n"),
        "<dl><dt>t</dt><dd><p>p1</p><p>p2</p></dd></dl>");
}

func testFieldList() {
    testing.assertEqual(
        h("text\n\n:one: first\n:two words: second\n   continued\n"),
        "<p>text</p><dl class=\"field-list\"><dt>one</dt><dd>first</dd><dt>two words</dt>" +
            "<dd>second continued</dd></dl>");
}

func testScanField() {
    testing.assertTrue(scanField(":a: b").ok);
    testing.assertEqual(scanField(":a\\: b: c").name, "a\\: b");
    testing.assertFalse(scanField(": a: b").ok);
    testing.assertFalse(scanField("::x").ok);
    testing.assertEqual(scanField(":name:   body").end, 9);
}

func testDocinfo() {
    def src as string init "Title\n=====\n\n:Author: Ada Lovelace\n:Version: 1.2\n" +
        ":Dedication: For Charles.\n\nBody.\n";
    def doc as doctree.Node init parse($src);
    def info as map of string to string init docinfo($doc);
    testing.assertEqual($info["author"], "Ada Lovelace");
    testing.assertEqual($info["version"], "1.2");
    testing.assertFalse(maps.has($info, "dedication"));
    testing.assertEqual(
        h($src),
        "<h1 id=\"title\" class=\"title\">Title</h1><dl class=\"docinfo\"><dt>Author</dt>" +
            "<dd>Ada Lovelace</dd><dt>Version</dt><dd>1.2</dd></dl>" +
            "<aside class=\"topic dedication\">" +
            "<p class=\"topic-title\">Dedication</p><p>For Charles.</p></aside><p>Body.</p>");
}

func testFieldListLaterIsNotDocinfo() {
    def doc as doctree.Node init parse("para\n\n:a: b\n");
    testing.assertEqual(len(docinfo($doc)), 0);
}

func testOptionList() {
    testing.assertEqual(
        h("-a            all\n--file=FILE   the file\n-v, --verbose\n    say more\n"),
        "<dl class=\"option-list\"><dt><code class=\"option\">-a</code></dt><dd>all</dd>" +
            "<dt><code class=\"option\">--file=FILE</code></dt><dd>the file</dd>" +
            "<dt><code class=\"option\">-v</code>, <code class=\"option\">--verbose</code></dt>" +
            "<dd>say more</dd></dl>");
}

func testOptionNeedsDescription() {
    testing.assertEqual(h("-1 is a number\n"), "<p>-1 is a number</p>");
    testing.assertEqual(h("--flag\n"), "<p>--flag</p>");
}

# --- line blocks ---

func testLineBlock() {
    testing.assertEqual(
        h("| one\n|   nested\n|\n| *two*\n  continued\n"),
        "<div class=\"line-block\"><div class=\"line\">one</div><div class=\"line-block\">" +
            "<div class=\"line\">nested</div><div class=\"line\"><br></div></div>" +
            "<div class=\"line\"><em>two</em> continued</div></div>");
}

# --- explicit markup ---

func testCommentsAreDropped() {
    testing.assertEqual(h(".. a comment\n   spanning lines\n\npara\n"), "<p>para</p>");
    testing.assertEqual(h("..\n\n  quoted\n"), "<blockquote><p>quoted</p></blockquote>");
}

func testUnknownDirectiveIsKeptAndReported() {
    def src as string init ".. frobnicate:: arg\n   body\n";
    testing.assertEqual(
        h($src),
        "<pre class=\"literal-block\"><code>.. frobnicate:: arg\n   body</code></pre>");
    testing.assertEqual(diagsOf($src), ["error 1: Unknown directive type \"frobnicate\"."]);
}

# --- inline markup ---

func testInlineBasics() {
    testing.assertEqual(
        h("*em* **strong** ``lit *x*`` `title`\n"),
        "<p><em>em</em> <strong>strong</strong> <code>lit *x*</code> <cite>title</cite></p>");
}

func testInlineStartRules() {
    # Not after a word character, not before whitespace, not quoted.
    testing.assertEqual(h("2*3*4 and a * b\n"), "<p>2*3*4 and a * b</p>");
    testing.assertEqual(h("\"*\" and (*)\n"), "<p>\"*\" and (*)</p>");
    testing.assertEqual(h("(*em*), \"*q*\"\n"), "<p>(<em>em</em>), \"<em>q</em>\"</p>");
}

func testInlineEndRules() {
    # The end-string must not follow whitespace and must be followed by
    # whitespace or punctuation.
    testing.assertEqual(h("*a *b*\n"), "<p><em>a *b</em></p>");
    testing.assertEqual(h("*a*b c*\n"), "<p><em>a*b c</em></p>");
}

func testInlineEscapes() {
    testing.assertEqual(h("\\*not em\\* and a\\ b\n"), "<p>*not em* and ab</p>");
    testing.assertEqual(h("*a\\*b*\n"), "<p><em>a*b</em></p>");
}

func testInlineUnterminated() {
    def src as string init "an **open strong\n";
    testing.assertEqual(h($src), "<p>an **open strong</p>");
    testing.assertEqual(
        diagsOf($src),
        ["warning 1: Inline strong start-string without end-string."]);
}

func testInlineAcrossLines() {
    testing.assertEqual(h("*em\nphasis*\n"), "<p><em>em phasis</em></p>");
}

func testInlineNodesWhiteBox() {
    def kids as list of doctree.Node init inlineNodes("a ``b`` c", 1, 0);
    testing.assertEqual(len($kids), 3);
    testing.assertEqual($kids[1].kind, "codespan");
    testing.assertEqual($kids[1].text, "b");
}

# --- diagnostics, strict mode, limits ---

func testCleanDocumentHasNoDiagnostics() {
    testing.assertEqual(len(check("Title\n=====\n\n- a\n- b\n\nText *em*.\n")), 0);
}

func testDiagnosticsLeaveTheTree() {
    def doc as doctree.Node init parse("- a\nb\n");
    testing.assertEqual(len(doctree.findAll($doc, "rst_diag")), 0);
}

func strictFails() {
    def opts as Options init defaultOptions();
    $opts.strict = true;
    return parse("- a\nb\n", $opts);
}

func testStrictThrows() {
    testing.assertThrows("strictFails", "rst");
}

func deepQuotes() {
    def parts as list of string init [];
    for (def k in 0..150) {
        $parts[] = strings.replicate(" ", $k) + "x";
        $parts[] = "";
    }
    return parse(strings.join($parts, "\n"));
}

func testDeepNestingIsALimitError() {
    testing.assertThrows("deepQuotes", "limit");
}

func deepLists() {
    def parts as list of string init [];
    for (def k in 0..150) {
        $parts[] = strings.replicate("  ", $k) + "- x";
        $parts[] = "";
    }
    return parse(strings.join($parts, "\n"));
}

# The module's own limit message reaches the caller once, not wrapped in itself.
# On jennifer-tiny the interpreter's call-depth limit (400) fires before
# MAX_DEPTH levels are reached, so there its message must arrive unwrapped
# (no "nests too deep" at all), and the module's own message is checked where
# parseBlocks starts past MAX_DEPTH.
func testDeepNestingMessageIsNotDoubled() {
    def expected as int init 1;
    if (meta.BUILD == "tinygo") {
        $expected = 0;
    }
    def message as string init "";
    try {
        deepQuotes();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        $message = $e.message;
    }
    testing.assertTrue($message != "");
    testing.assertEqual(strings.count($message, "nests too deep"), $expected);
    $message = "";
    try {
        parseBlocks(["x"], 1, 0, Nest{depth: MAX_DEPTH + 1, nodes: 0}, true);
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        $message = $e.message;
    }
    testing.assertEqual(strings.count($message, "nests too deep"), 1);
}

func testDeepListsAreALimitError() {
    testing.assertThrows("deepLists", "limit");
}

func testManyNodesStillParse() {
    def parts as list of string init [];
    for (def k in 0..2000) {
        $parts[] = "- item *{$k}*";
    }
    def doc as doctree.Node init parse(strings.join($parts, "\n"));
    testing.assertEqual(len($doc.children[0].children), 2000);
}

# --- other renderers ---

func testAnsiRendering() {
    def out as string init regex.replace(
        '\x1b\[[0-9;]*m',
        toAnsi("Title\n=====\n\n- a\n- b\n\n| x\n|  y\n"),
        "");
    testing.assertContains($out, "Title");
    testing.assertContains($out, "  - a");
    testing.assertContains($out, "x\n    y");
}

func testXhtmlRendering() {
    testing.assertEqual(toXhtml("a\n\n----\n\nb\n"), "<p>a</p><hr /><p>b</p>");
}

func testPdfRenderingOfTheTree() {
    def doc as doctree.Node init parse("Title\n=====\n\n- a\n- b\n\nterm\n    def\n\n| line\n");
    def out as bytes init doctree.renderPdf($doc, doctree.pdfDefaults());
    testing.assertTrue(len($out) > 500);
}

# --- hyperlink references and targets ---

func testNamedReferenceAndTarget() {
    testing.assertEqual(
        h("See Python_.\n\n.. _Python: https://www.python.org/\n"),
        "<p>See <a href=\"https://www.python.org/\">Python</a>.</p>");
}

func testPhraseReferenceIsCaseAndSpaceInsensitive() {
    testing.assertEqual(
        h("A `Big   Name`_ here.\n\n.. _big name: https://x.example/\n"),
        "<p>A <a href=\"https://x.example/\">Big   Name</a> here.</p>");
}

func testEmbeddedUriDefinesATarget() {
    testing.assertEqual(
        h("`Docs <https://d.example/>`_ and Docs_ again.\n"),
        "<p><a href=\"https://d.example/\">Docs</a> and " +
            "<a href=\"https://d.example/\">Docs</a> again.</p>");
    # With `__` it does not.
    testing.assertEqual(
        diagsOf("`Docs <https://d.example/>`__ and Docs_ again.\n"),
        ["error 1: Unknown target name: \"docs\"."]);
}

func testEmbeddedUriWithoutText() {
    testing.assertEqual(
        h("`<https://d.example/>`_\n"),
        "<p><a href=\"https://d.example/\">https://d.example/</a></p>");
}

func testEmbeddedAlias() {
    testing.assertEqual(
        h("`the site <home_>`_\n\n.. _home: https://h.example/\n"),
        "<p><a href=\"https://h.example/\">the site</a></p>");
}

func testIndirectTargetChain() {
    def src as string init "a_\n\n.. _a: b_\n.. _b: `c`_\n.. _c: https://c.example/\n";
    testing.assertEqual(h($src), "<p><a href=\"https://c.example/\">a</a></p>");
}

func testIndirectTargetLoopIsUnknown() {
    def src as string init "a_\n\n.. _a: b_\n.. _b: a_\n";
    testing.assertEqual(diagsOf($src), ["error 1: Unknown target name: \"a\"."]);
}

func testTargetUriMayWrap() {
    testing.assertEqual(
        h("x_\n\n.. _x: https://example.org/a/very/\n   long/path\n"),
        "<p><a href=\"https://example.org/a/very/long/path\">x</a></p>");
}

func testQuotedTargetNameWithColon() {
    testing.assertEqual(
        h("`a:b`_\n\n.. _`a:b`: https://ab.example/\n"),
        "<p><a href=\"https://ab.example/\">a:b</a></p>");
}

func testAnonymousReferencesPairInOrder() {
    def src as string init "one__ and `two`__\n\n__ https://1.example/\n\n" +
        ".. __: https://2.example/\n";
    testing.assertEqual(
        h($src),
        "<p><a href=\"https://1.example/\">one</a> and <a href=\"https://2.example/\">two</a></p>");
}

func testAnonymousMismatch() {
    testing.assertEqual(
        diagsOf("one__ and two__\n\n__ https://1.example/\n"),
        ["error 1: Anonymous hyperlink mismatch: 2 references but 1 targets."]);
}

func testSectionTitleIsAnImplicitTarget() {
    def src as string init "Intro\n=====\n\nx\n\nUsage\n=====\n\nSee Intro_ or `usage`_.\n";
    testing.assertContains(h($src), "<a href=\"#intro\">Intro</a> or <a href=\"#usage\">usage</a>");
}

func testInternalTargetGivesTheNextElementAnId() {
    testing.assertEqual(
        h("go_\n\n.. _go:\n\nThe place.\n"),
        "<p><a href=\"#go\">go</a></p><p id=\"go\">The place.</p>");
    # Before a section title, it points at the title's own id.
    testing.assertContains(
        h(".. _top:\n\nA Title\n=======\n\nBack to top_.\n"),
        "<a href=\"#a-title\">top</a>");
}

func testInternalTargetAtTheEnd() {
    testing.assertEqual(h("e_\n\n.. _e:\n"), "<p><a href=\"#e\">e</a></p><div id=\"e\"></div>");
}

func testInlineTarget() {
    testing.assertEqual(
        h("A _`key term` and key-term later: `key term`_.\n"),
        "<p>A <span id=\"key-term\" class=\"target\">key term</span> and key-term later: " +
            "<a href=\"#key-term\">key term</a>.</p>");
}

func testUnknownTarget() {
    def src as string init "nowhere_ here\n";
    testing.assertEqual(h($src), "<p>nowhere_ here</p>");
    testing.assertEqual(diagsOf($src), ["error 1: Unknown target name: \"nowhere\"."]);
}

func testDuplicateTarget() {
    def src as string init "x_\n\n.. _x: https://1.example/\n.. _x: https://2.example/\n";
    testing.assertEqual(diagsOf($src), ["warning 4: Duplicate explicit target name: \"x\"."]);
}

func testNameReferenceBoundaries() {
    # Not a reference: an underscore inside a word, or a name stuck to a word.
    testing.assertEqual(
        h("snake_case and __init__ and a_b_c\n"),
        "<p>snake_case and __init__ and a_b_c</p>");
    # A name may hold single internal punctuation.
    testing.assertEqual(
        h("see web-site_.\n\n.. _web-site: https://w.example/\n"),
        "<p>see <a href=\"https://w.example/\">web-site</a>.</p>");
    # An escaped underscore is literal.
    testing.assertEqual(h("name\\_ here\n"), "<p>name_ here</p>");
}

func testJavascriptTargetIsFiltered() {
    testing.assertEqual(h("x_\n\n.. _x: javascript:alert(1)\n"), "<p><a href=\"#\">x</a></p>");
    testing.assertEqual(h("`x <javascript:alert(1)>`_\n"), "<p><a href=\"#\">x</a></p>");
}

func testStandaloneLinks() {
    testing.assertEqual(
        h("Visit https://example.com/a?b=1. Mail ada@example.org, or mailto:b@example.org!\n"),
        "<p>Visit <a href=\"https://example.com/a?b=1\">https://example.com/a?b=1</a>. Mail " +
            "<a href=\"mailto:ada@example.org\">ada@example.org</a>, or " +
            "<a href=\"mailto:b@example.org\">mailto:b@example.org</a>!</p>");
    # Not inside a word, and not inside literals.
    testing.assertEqual(
        h("xhttps://a.example ``https://b.example``\n"),
        "<p>xhttps://a.example <code>https://b.example</code></p>");
}

# --- footnotes and citations ---

func testFootnoteKinds() {
    def src as string init "a [1]_ b [#]_ c [#n]_ d [*]_\n\n" +
        ".. [1] one\n.. [#] two\n.. [#n] three\n.. [*] four\n";
    def out as string init h($src);
    testing.assertContains(
        $out,
        "<a id=\"footnote-reference-1\" class=\"footnote-reference\" href=\"#footnote-1\" " +
            "role=\"doc-noteref\">[1]</a>");
    testing.assertContains($out, "href=\"#footnote-2\" role=\"doc-noteref\">[2]</a>");
    testing.assertContains($out, "href=\"#footnote-3\" role=\"doc-noteref\">[3]</a>");
    testing.assertContains($out, "href=\"#footnote-sym-1\" role=\"doc-noteref\">[*]</a>");
    testing.assertContains(
        $out,
        "<aside id=\"footnote-3\" class=\"footnote\" role=\"doc-footnote\"><span class=\"label\">" +
            "<a role=\"doc-backlink\" href=\"#footnote-reference-3\">[3]</a></span>" +
            "<p>three</p></aside>");
    testing.assertEqual(len(check($src)), 0);
}

func testAutoNumbersSkipManualOnes() {
    def src as string init "[#]_ [#]_\n\n.. [1] manual\n.. [#] auto a\n.. [#] auto b\n";
    def doc as doctree.Node init parse($src);
    def notes as list of doctree.Node init doctree.findAll($doc, "footnote");
    testing.assertEqual($notes[1].attrs["label"], "2");
    testing.assertEqual($notes[2].attrs["label"], "3");
}

func testSymbolFootnotesCycle() {
    testing.assertEqual(symbolLabel(0), "*");
    testing.assertEqual(symbolLabel(1), "\u2020");
    testing.assertEqual(symbolLabel(10), "**");
}

func testFootnoteWithoutReferenceHasNoBacklink() {
    testing.assertEqual(
        h(".. [1] lonely\n"),
        "<aside id=\"footnote-1\" class=\"footnote\" role=\"doc-footnote\">" +
            "<span class=\"label\">[1]</span>" +
            "<p>lonely</p></aside>");
}

func testUnknownFootnoteReference() {
    def src as string init "x [7]_\n";
    testing.assertEqual(h($src), "<p>x [7]_</p>");
    testing.assertEqual(diagsOf($src), ["error 1: Unknown footnote reference: \"[7]_\"."]);
}

func testCitation() {
    testing.assertEqual(
        h("See [CIT2002]_.\n\n.. [CIT2002] A book.\n"),
        "<p>See <a class=\"citation-reference\" href=\"#citation-cit2002\">[CIT2002]</a>.</p>" +
            "<aside id=\"citation-cit2002\" class=\"citation\">" +
            "<span class=\"label\">[CIT2002]</span>" +
            "<p>A book.</p></aside>");
    testing.assertEqual(diagsOf("See [Nope]_.\n"), ["error 1: Unknown target name: \"nope\"."]);
}

func testFootnoteBodyHoldsBlocks() {
    def doc as doctree.Node init parse(".. [1] First.\n\n   - a list\n   - inside\n");
    testing.assertEqual(len($doc.children[0].children), 2);
    testing.assertEqual($doc.children[0].children[1].kind, "list");
}

# --- substitutions ---

func testSubstitutionReplace() {
    testing.assertEqual(
        h("I |like| it.\n\n.. |like| replace:: *really* like\n"),
        "<p>I <em>really</em> like it.</p>");
}

func testSubstitutionCaseFallbackAndLink() {
    testing.assertEqual(
        h("|Site|_\n\n.. |site| replace:: the site\n.. _site: https://s.example/\n"),
        "<p><a href=\"https://s.example/\">the site</a></p>");
}

func testSubstitutionImage() {
    testing.assertEqual(
        h("A |logo| here.\n\n.. |logo| image:: logo.png\n   :alt: Logo\n   :width: 20\n" +
            "   :target: https://l.example/\n"),
        "<p>A <a href=\"https://l.example/\"><img src=\"logo.png\" alt=\"Logo\" width=\"20\"></a>" +
            " here.</p>");
}

func testSubstitutionUnicode() {
    testing.assertEqual(
        h("|c| 2026\n\n.. |c| unicode:: U+00A9 .. copyright sign\n"),
        "<p>\u00A9 2026</p>");
    testing.assertEqual(unicodeText("0x41 &#66; x43 U+1F600 word"), "ABC\U0001F600word");
}

func testUndefinedAndCircularSubstitutions() {
    testing.assertEqual(diagsOf("|x|\n"), ["error 1: Undefined substitution referenced: \"x\"."]);
    def src as string init "|a|\n\n.. |a| replace:: |b|\n.. |b| replace:: |a|\n";
    testing.assertContains(
        strings.join(diagsOf($src), "\n"),
        "Circular substitution definition referenced");
}

func testUnsupportedSubstitutionDirective() {
    testing.assertEqual(
        diagsOf(".. |d| date::\n"),
        ["error 1: Substitution definition \"d\" uses the unsupported directive \"date\"."]);
}

func testPipeInTextIsNotASubstitution() {
    testing.assertEqual(h("a | b and x|y|z\n"), "<p>a | b and x|y|z</p>");
}

# --- roles ---

func testRoles() {
    testing.assertEqual(
        h(":emphasis:`e` :strong:`s` :literal:`l` :code:`c` `H`:sub: :sup:`2` :title:`T`\n"),
        "<p><em>e</em> <strong>s</strong> <code>l</code> <code>c</code> <sub>H</sub> " +
            "<sup>2</sup> " +
            "<cite>T</cite></p>");
    testing.assertEqual(h(":math:`x^2`\n"), "<p><span class=\"math\">\\(x^2\\)</span></p>");
}

func testPepRfcAndAbbr() {
    testing.assertEqual(
        h(":pep:`8` :rfc:`2822` :abbr:`LIFO (last in, first out)`\n"),
        "<p><a href=\"https://peps.python.org/pep-0008/\">PEP 8</a> " +
            "<a href=\"https://datatracker.ietf.org/doc/html/rfc2822\">RFC 2822</a> " +
            "<abbr title=\"last in, first out\">LIFO</abbr></p>");
    testing.assertEqual(
        diagsOf(":pep:`eight`\n"),
        ["error 1: PEP number must be a number from 0 to 9999; \"eight\" is invalid."]);
}

# :rfc: takes a section after `#` as docutils does (kept as the URL fragment),
# and its numbers start at 1; roleLink is the same check for other readers.
func testRfcSectionAndRange() {
    testing.assertEqual(
        h(":rfc:`2822#section-3`\n"),
        "<p><a href=\"https://datatracker.ietf.org/doc/html/rfc2822#section-3\">RFC 2822</a></p>");
    testing.assertEqual(
        diagsOf(":rfc:`0`\n"),
        ["error 1: RFC number must be a number from 1 to 99999; \"0\" is invalid."]);
    testing.assertEqual(
        diagsOf(":rfc:`2822#`\n"),
        ["error 1: RFC number must be a number from 1 to 99999; \"2822#\" is invalid."]);
    testing.assertEqual(diagsOf(":pep:`0` :rfc:`1`\n"), []);
    testing.assertEqual(roleLink("RFC", "1#a").url, "https://datatracker.ietf.org/doc/html/rfc1#a");
    testing.assertEqual(roleLink("pep-reference", "8").url, "https://peps.python.org/pep-0008/");
    testing.assertThrows("roleLinkBadNumber", "rst");
    testing.assertThrows("roleLinkBadRole", "rst");
}

func roleLinkBadNumber() {
    roleLink("pep", "10000");
}

func roleLinkBadRole() {
    roleLink("abbr", "x");
}

func testUnknownRoleIsKeptAsText() {
    def src as string init "a :nope:`x` b\n";
    testing.assertEqual(h($src), "<p>a :nope:`x` b</p>");
    testing.assertEqual(diagsOf($src), ["error 1: Unknown interpreted text role \"nope\"."]);
}

func testRoleAndReferenceTogetherIsAnError() {
    testing.assertContains(strings.join(diagsOf(":emphasis:`x`_\n"), "\n"), "Mismatch");
}

func testColonsInProseAreNotRoles() {
    testing.assertEqual(
        h("Note: time 10:30, see http://x.example/a:b\n"),
        "<p>Note: time 10:30, see <a href=\"http://x.example/a:b\">http://x.example/a:b</a></p>");
}

# --- diagnostics come out in line order ---

func testDiagnosticsAreSorted() {
    def src as string init "nowhere_\n\n- a\nb\n\n|undef|\n";
    def ds as list of Diagnostic init check($src);
    testing.assertEqual(len($ds), 3);
    testing.assertTrue($ds[0].line <= $ds[1].line and $ds[1].line <= $ds[2].line);
}

func testEmptyFootnoteStillNumbered() {
    testing.assertContains(h("x [#]_\n\n.. [#]\n"), "href=\"#footnote-1\"");
}

# --- grid tables ---

func testGridTableHeaderAndRowspan() {
    def src as string init "+-----+-----+\n| a   | b   |\n+=====+=====+\n| 1   | 2   |\n" +
        "|     |     |\n" +
        "| x   | - p |\n+-----+ - q |\n| w   |     |\n+-----+-----+\n";
    testing.assertEqual(
        h($src),
        "<table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td><p>1</p><p>x</p></td>" +
            "<td rowspan=\"2\"><p>2</p><ul><li>p</li><li>q</li></ul></td></tr><tr><td>w</td></tr>" +
            "</tbody></table>");
    testing.assertEqual(diagsOf($src), []);
}

func testGridTableColspanWithoutHeader() {
    testing.assertEqual(
        h("+---+---+\n| span  |\n+---+---+\n| a | b |\n+---+---+\n"),
        "<table><tbody><tr><td colspan=\"2\">span</td></tr><tr><td>a</td><td>b</td></tr>" +
            "</tbody></table>");
}

func testGridTableTreeShape() {
    def t as doctree.Node init parse("+---+---+\n| a | b |\n+===+===+\n| c | d |\n" +
        "+---+---+\n").children[0];
    testing.assertEqual($t.kind, "table");
    testing.assertEqual($t.attrs["headerRows"], "1");
    testing.assertEqual(len($t.children), 2);
    testing.assertEqual(doctree.text($t.children[1].children[1]), "d");
}

func testMalformedGridTablesAreKept() {
    def ragged as string init "+---+---+\n| a | b |\n+---+--+\n";
    testing.assertEqual(
        h($ragged),
        "<pre class=\"literal-block\"><code>+---+---+\n| a | b |\n+---+--+</code></pre>");
    testing.assertEqual(
        diagsOf($ragged),
        ["error 1: Malformed table: the lines are not all the same width."]);
    # A missing inner `|` is not an error: the row is one cell, and the table one
    # column, since no cell ends at the inner `+`.
    testing.assertEqual(
        h("+---+---+\n| a   b |\n+---+---+\n"),
        "<table><tbody><tr><td>a   b</td></tr></tbody></table>");
    # A box that never closes leaves the grid unfilled.
    def open as list of list of string init [
        strings.chars("+--+"),
        strings.chars("|  |"),
        strings.chars("+  +")
    ];
    testing.assertEqual(len(scanGrid(Grid{rows: $open})), 0);
    testing.assertEqual(
        diagsOf("+---+\n| a |\n| b |\n"),
        ["error 1: Malformed table: no bottom table border found."]);
}

func testGridTableInsideAListItem() {
    testing.assertEqual(
        h("- item\n\n  +---+\n  | x |\n  +---+\n"),
        "<ul><li><p>item</p><table><tbody><tr><td>x</td></tr></tbody></table></li></ul>");
}

# --- simple tables ---

func testSimpleTable() {
    def src as string init "=====  =====\nA      B\n=====  =====\n1      2\n       more\n" +
        "3      4\n=====  =====\n";
    testing.assertEqual(
        h($src),
        "<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2 " +
            "more</td></tr>" +
            "<tr><td>3</td><td>4</td></tr></tbody></table>");
}

func testSimpleTableWithoutHeaderAndLongLastColumn() {
    testing.assertEqual(
        h("===  ===\na    b runs on\nc    d\n===  ===\n"),
        "<table><tbody><tr><td>a</td><td>b runs on</td></tr><tr><td>c</td><td>d</td></tr>" +
            "</tbody></table>");
}

func testSimpleTableColumnSpans() {
    def src as string init "=====  =====  =====\n1      2      3\n------------  -----\n" +
        "x      y      z\n=====  =====  =====\n";
    testing.assertEqual(
        h($src),
        "<table><tbody><tr><td colspan=\"2\">1      2</td><td>3</td></tr>" +
            "<tr><td>x</td><td>y</td><td>z</td></tr></tbody></table>");
}

func testMalformedSimpleTables() {
    testing.assertEqual(
        diagsOf("===  ===\nab   c\naxxxxx d\n===  ===\n"),
        ["error 1: Malformed table: text in a column margin."]);
    def open as string init "===  ===\na    b\n\nafter\n";
    testing.assertEqual(
        diagsOf($open),
        ["error 1: Malformed table: no bottom table border found."]);
    testing.assertContains(h($open), "<p>after</p>");
    testing.assertEqual(
        diagsOf("===  ===\na    b\n---\nc    d\n===  ===\n"),
        ["error 1: Malformed table: a column span underline does not match the columns."]);
}

func testTableIsATarget() {
    testing.assertEqual(
        h(".. _tbl:\n\n===  ===\na    b\n===  ===\n\nSee tbl_.\n"),
        "<table id=\"tbl\"><tbody><tr><td>a</td><td>b</td></tr></tbody></table><p>See <a " +
            "href=\"#tbl\">tbl</a>.</p>");
}

# --- directives: admonitions and friends ---

func testAdmonitionDirectives() {
    testing.assertEqual(
        h(".. note:: Be *careful*.\n\n   Second para.\n"),
        "<div class=\"admonition admonition-note\"><p class=\"admonition-title\">Note</p>" +
            "<p>Be <em>careful</em>.</p><p>Second para.</p></div>");
    for (def kind in ADMONITIONS) {
        testing.assertContains(h(".. " + $kind + ":: x\n"), "admonition-" + $kind);
    }
    testing.assertEqual(
        h(".. admonition:: My Title\n\n   Body.\n"),
        "<div class=\"admonition admonition-my-title\"><p class=\"admonition-title\">My Title</p>" +
            "<p>Body.</p></div>");
}

func testDirectiveClassAndNameOptions() {
    testing.assertEqual(
        h(".. warning::\n   :class: Big Red\n   :name: my-warn\n\n   Watch out.\n\n" +
            "See my-warn_.\n"),
        "<div id=\"my-warn\" class=\"admonition admonition-warning big red\"><p " +
            "class=\"admonition-title\">Warning</p>" +
            "<p>Watch out.</p></div><p>See <a href=\"#my-warn\">my-warn</a>.</p>");
}

func testDirectiveErrorsKeepTheSource() {
    testing.assertEqual(
        h(".. note::\n"),
        "<pre class=\"literal-block\"><code>.. note::</code></pre>");
    testing.assertEqual(
        diagsOf(".. note::\n"),
        ["error 1: The \"note\" admonition is empty; content is required."]);
    testing.assertEqual(
        diagsOf(".. admonition::\n\n   body\n"),
        ["error 1: The \"admonition\" directive needs a title."]);
    testing.assertEqual(
        diagsOf(".. note::\n   :bogus: 1\n\n   x\n"),
        ["error 1: Unknown option \"bogus\" for the \"note\" directive; ignored."]);
}

func testIncludeIsRefused() {
    def src as string init ".. include:: /etc/passwd\n";
    testing.assertEqual(
        h($src),
        "<pre class=\"literal-block\"><code>.. include:: /etc/passwd</code></pre>");
    testing.assertEqual(
        diagsOf($src),
        ["error 1: The \"include\" directive is not supported (rst reads no files)."]);
}

func testTopicSidebarRubric() {
    testing.assertEqual(
        h(".. topic:: A long\n   title here\n\n   Body.\n"),
        "<aside class=\"topic\"><p class=\"topic-title\">A long title here</p><p>" +
            "Body.</p></aside>");
    testing.assertEqual(
        h(".. sidebar:: Side\n\n   Body.\n"),
        "<aside class=\"topic sidebar\"><p class=\"topic-title\">Side</p><p>Body.</p></aside>");
    testing.assertEqual(h(".. rubric:: A *rubric*\n"), "<p class=\"rubric\">A <em>rubric</em></p>");
}

func testQuoteDirectivesKeepTheAttribution() {
    testing.assertEqual(
        h(".. epigraph::\n\n   No matter where you go.\n\n   -- Buckaroo Banzai\n"),
        "<blockquote class=\"epigraph\"><p>No matter where you go.</p>" +
            "<p class=\"attribution\">—Buckaroo Banzai</p></blockquote>");
}

func testContainerAndClass() {
    testing.assertEqual(
        h(".. container:: custom Two\n\n   Inside.\n"),
        "<div class=\"custom two\"><p>Inside.</p></div>");
    testing.assertEqual(
        h(".. compound::\n\n   Text.\n"),
        "<div class=\"compound\"><p>Text.</p></div>");
    testing.assertEqual(
        h(".. class:: special\n\nThis one.\n\nNot this.\n"),
        "<p class=\"special\">This one.</p><p>Not this.</p>");
    testing.assertEqual(
        h(".. class:: k\n\n   One.\n\n   Two.\n"),
        "<p class=\"k\">One.</p><p class=\"k\">Two.</p>");
    testing.assertEqual(
        diagsOf("Para.\n\n.. class:: x\n"),
        ["warning 3: The \"class\" directive has no element after it to apply to."]);
}

# --- directives: literal content ---

func testCodeDirectives() {
    def src as string init ".. code-block:: Python\n   :linenos:\n\n   def f():\n       return 1\n";
    testing.assertEqual(
        h($src),
        "<pre><code class=\"language-python\">def f():\n    return 1</code></pre>");
    testing.assertEqual(diagsOf($src), []);
    testing.assertEqual(h(".. code::\n\n   plain\n"), "<pre><code>plain</code></pre>");
    testing.assertEqual(
        h(".. sourcecode:: c\n\n   x;\n"),
        "<pre><code class=\"language-c\">x;</code></pre>");
}

func testMathDirective() {
    testing.assertEqual(
        h(".. math::\n\n   a^2 + b^2 = c^2\n\n   x = y\n"),
        "<div class=\"math\">\\[a^2 + b^2 = c^2\\]</div><div class=\"math\">\\[x = y\\]</div>");
    testing.assertEqual(h(".. math:: e = mc^2\n"), "<div class=\"math\">\\[e = mc^2\\]</div>");
}

func testRawDirectiveIsGated() {
    def src as string init ".. raw:: html\n\n   <b>hi</b>\n\n.. raw:: latex\n\n   \\foo\n";
    testing.assertEqual(h($src), "&lt;b&gt;hi&lt;/b&gt;");
    def o as Options;
    $o.allowRawHtml = true;
    testing.assertEqual(toHtml($src, $o), "<b>hi</b>");
    testing.assertEqual(
        diagsOf(".. raw:: html\n   :file: x.html\n"),
        [
            "error 1: The \"raw\" directive's :file: and :url: options are not supported (rst " +
                "reads no files)."
        ]);
}

# --- directives: images and figures ---

func testImageDirective() {
    testing.assertEqual(
        h(".. image:: pic.png\n   :alt: A picture\n   :width: 100\n   :align: center\n" +
            "   :target: https://example.org\n"),
        "<p><a href=\"https://example.org\"><img src=\"pic.png\" alt=\"A picture\" " +
            "class=\"align-center\" width=\"100\"></a></p>");
    testing.assertEqual(
        h(".. image:: long/\n   path.png\n"),
        "<p><img src=\"long/path.png\" alt=\"long/path.png\"></p>");
    testing.assertEqual(
        h(".. image:: javascript:alert(1)\n"),
        "<p><img src=\"#\" alt=\"javascript:alert(1)\"></p>");
}

func testFigureDirective() {
    testing.assertEqual(
        h(".. figure:: fig.png\n   :figclass: wide\n\n   The *caption*.\n\n   A legend.\n"),
        "<figure class=\"wide\"><img src=\"fig.png\" alt=\"fig.png\"><figcaption><p>The <em>" +
            "caption</em>.</p>" +
            "<div class=\"legend\"><p>A legend.</p></div></figcaption></figure>");
    testing.assertEqual(
        h(".. figure:: f.png\n\n   ..\n\n   Legend only.\n"),
        "<figure><img src=\"f.png\" alt=\"f.png\"><figcaption><div class=\"legend\"><p>Legend " +
            "only.</p></div></figcaption></figure>");
    testing.assertEqual(
        h(".. figure:: f.png\n   :name: fig1\n\n   Cap.\n\nSee fig1_.\n"),
        "<figure id=\"fig1\"><img src=\"f.png\" alt=\"f.png\"><figcaption><p>Cap.</p>" +
            "</figcaption></figure>" +
            "<p>See <a href=\"#fig1\">fig1</a>.</p>");
    testing.assertEqual(
        diagsOf(".. figure:: f.png\n\n   - not a caption\n"),
        ["error 1: A figure's caption must be a paragraph or an empty comment."]);
}

# An image or figure's width, height, scale and align are checked as docutils
# checks them; a bad value is an error and the directive is kept as a literal
# block. In a substitution definition `align` takes top / middle / bottom.
func testImageOptionValues() {
    testing.assertEqual(
        diagsOf(".. image:: a.png\n   :width: 50%\n   :height: 2.5em\n   :scale: 50 %\n" +
            "   :align: Right\n"),
        []);
    testing.assertEqual(
        diagsOf(".. image:: a.png\n   :width: wide\n"),
        [
            "error 1: The \"image\" directive's :width: must be a length or a percentage;" +
                " \"wide\" is invalid."
        ]);
    testing.assertEqual(
        diagsOf(".. image:: a.png\n   :height: 50%\n"),
        ["error 1: The \"image\" directive's :height: must be a length; \"50%\" is invalid."]);
    testing.assertEqual(
        diagsOf(".. figure:: a.png\n   :scale: -5\n"),
        [
            "error 1: The \"figure\" directive's :scale: must be a non-negative whole percentage;" +
                " \"-5\" is invalid."
        ]);
    testing.assertEqual(
        diagsOf(".. figure:: a.png\n   :align: top\n"),
        [
            "error 1: The \"figure\" directive's :align: must be \"left\", \"center\" " +
                "or \"right\"; \"top\" is invalid."
        ]);
    testing.assertEqual(
        h(".. image:: a.png\n   :width: 1.2.3\n"),
        "<pre class=\"literal-block\"><code>.. image:: a.png\n   :width: 1.2.3</code></pre>");
    testing.assertEqual(diagsOf("|x|\n\n.. |x| image:: a.png\n   :align: middle\n"), []);
    testing.assertEqual(
        diagsOf("|x|\n\n.. |x| image:: a.png\n   :align: left\n"),
        [
            "error 1: Undefined substitution referenced: \"x\".",
            "error 3: The \"image\" directive's :align: must be \"top\", \"middle\" " +
                "or \"bottom\"; \"left\" is invalid."
        ]);
}

# --- directives: contents ---

func testContentsDirective() {
    testing.assertEqual(
        h("Title\n=====\n\n.. contents:: Table\n   :depth: 1\n\nOne\n---\n\nSub\n~~~\n\n" +
            "Two\n---\n"),
        # The document title is not listed, as in docutils.
        "<h1 id=\"title\" class=\"title\">Title</h1>" +
            "<nav class=\"toc\" role=\"doc-toc\"><p class=\"toc-title\">Table</p>" +
            "<ul><li><a href=\"#one\">One</a></li><li><a href=\"#two\">Two</a></li></ul></nav>" +
            "<h2 id=\"one\">One</h2><h3 id=\"sub\">Sub</h3><h2 id=\"two\">Two</h2>");
    testing.assertContains(
        h(".. contents::\n\nA\n=\n\nB\n-\n"),
        "<p class=\"toc-title\">Contents</p><ul><li><a href=\"#a\">A</a><ul><li><a href=\"#b\">" +
            "B</a></li></ul></li></ul>");
}

func testLocalContents() {
    def src as string init "Doc\n===\n\nA\n---\n\n.. contents::\n   :local:\n\nA1\n~~\n\nA2\n~~\n" +
        "\nB\n---\n\nB1\n~~\n";
    testing.assertContains(
        h($src),
        "<aside class=\"topic contents local\"><ul><li><a href=\"#a1\">A1</a></li><li><a " +
            "href=\"#a2\">A2</a></li></ul></aside>");
}

func testNestedContentsIsReported() {
    testing.assertEqual(
        diagsOf(".. note::\n\n   .. contents::\n"),
        ["error 3: The \"contents\" directive is only supported at the top level of a document."]);
}

# --- directives: list and CSV tables ---

func testListTable() {
    def src as string init ".. list-table:: Frozen\n   :header-rows: 1\n   :stub-columns: 1\n\n" +
        "   * - Treat\n     - Qty\n   * - Albatross\n     - 2.99\n";
    testing.assertEqual(
        h($src),
        "<table><caption>Frozen</caption><thead><tr><th class=\"stub\">Treat</th><th>Qty</th>" +
            "</tr></thead>" +
            "<tbody><tr><td class=\"stub\">Albatross</td><td>2.99</td></tr></tbody></table>");
    testing.assertEqual(diagsOf($src), []);
}

func testListTableMustBeUniform() {
    testing.assertEqual(
        diagsOf(".. list-table::\n\n   * - a\n     - b\n   * - c\n"),
        [
            "error 1: The \"list-table\" directive needs a uniform two-level bullet list. " +
                "Its rows have different numbers of cells."
        ]);
    testing.assertEqual(
        diagsOf(".. list-table::\n\n   Just a paragraph.\n"),
        ["error 1: The \"list-table\" directive needs a uniform two-level bullet list."]);
    testing.assertEqual(
        diagsOf(".. list-table::\n   :header-rows: 5\n\n   * - a\n"),
        ["error 1: The \"list-table\" directive's :header-rows: is not a row count of the table."]);
}

func testCsvTable() {
    def src as string init ".. csv-table:: Prices\n   :header: \"Treat\", \"Price\"\n" +
        "   :widths: 10, 5\n\n" +
        "   \"Albatross\", 2.99\n   \"Crunchy, Frog\", 1.49\n   *short*\n";
    testing.assertEqual(
        h($src),
        "<table><caption>Prices</caption><thead><tr><th>Treat</th><th>Price</th></tr>" +
            "</thead><tbody>" +
            "<tr><td>Albatross</td><td>2.99</td></tr><tr><td>Crunchy, Frog</td><td>1.49</td></tr>" +
            "<tr><td><em>short</em></td><td></td></tr></tbody></table>");
    testing.assertEqual(diagsOf($src), []);
    testing.assertEqual(
        h(".. csv-table::\n   :delim: ;\n   :header-rows: 1\n\n   a;b\n   1;2\n"),
        "<table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr>" +
            "</tbody></table>");
}

func testCsvTableReadsNoFiles() {
    testing.assertEqual(
        diagsOf(".. csv-table::\n   :file: x.csv\n"),
        [
            "error 1: The \"csv-table\" directive's :file: and :url: options are not supported " +
                "(rst reads no files)."
        ]);
}

func testMalformedCsvHeaderIsReported() {
    testing.assertEqual(
        diagsOf(".. csv-table:: T\n   :header: a, \"b\n\n   1, 2\n"),
        ["error 1: The \"csv-table\" directive's :header: is not valid CSV."]);
}

func hugeCsvTable() {
    return parse(".. csv-table::\n\n" + strings.replicate("   a,b\n", 10001));
}

func testHugeTableIsALimitError() {
    testing.assertThrows("hugeCsvTable", "limit");
}

# limitMessage parses src and returns the "limit" error's message ("" when the
# parse does not throw one).
func limitMessage(src as string) {
    try {
        parse($src);
    } catch (e) {
        if ($e.kind == "limit") {
            return $e.message;
        }
        throw $e;
    }
    return "";
}

# A simple table and a grid table over MAX_TABLE_CELLS are kind "limit" too:
# 10,001 rows of two cells, and 201 rows of 100.
func testHugeSimpleAndGridTablesAreLimitErrors() {
    testing.assertEqual(MAX_TABLE_CELLS, 20000);
    def simple as string init "=  =\n" + strings.replicate("a  b\n", 10001) + "=  =\n";
    testing.assertContains(limitMessage($simple), "table too large");
    def border as string init strings.replicate("+-", 100) + "+\n";
    def row as string init strings.replicate("|a", 100) + "|\n";
    def grid as string init $border + strings.replicate($row + $border, 201);
    testing.assertContains(limitMessage($grid), "table too large");
}

# Each definition uses the next one 50 times: a few hundred bytes that would
# expand to 50^4 nodes. The budget is checked before anything is expanded.
func substitutionBomb() {
    def src as string init "Text |a0|.\n\n";
    for (def k in 0..4) {
        $src = $src + ".. |a{$k}| replace::" + strings.replicate(" |a{$k + 1}|", 50) + "\n";
    }
    return parse($src + ".. |a4| replace:: x\n");
}

func testSubstitutionBombIsALimitError() {
    testing.assertThrows("substitutionBomb", "limit");
}

# A chain nine definitions deep, each using the next four times (|a7| seven
# times), that expands past MAX_NODES only through the eighth nesting level,
# the last one `substitute` expands. The budget must count that level too, so
# the document is refused before expansion, not by the slow late node count.
func testSubstitutionBudgetCountsEveryLevel() {
    def src as string init "Text |a0|.\n\n";
    for (def k in 0..7) {
        $src = $src + ".. |a{$k}| replace::" + strings.replicate(" |a{$k + 1}|", 4) + "\n";
    }
    $src = $src + ".. |a7| replace::" + strings.replicate(" |a8|", 7) + "\n.. |a8| replace:: x\n";
    def message as string init "";
    try {
        parse($src);
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        $message = $e.message;
    }
    testing.assertContains($message, "substitutions expand past");
}

func testNestedSubstitutionsWithinBudget() {
    testing.assertEqual(
        h("|a| |a|\n\n.. |a| replace:: |b| |b|\n.. |b| replace:: x\n"),
        "<p>x x x x</p>");
}

func testTablesAndDirectivesRenderToAnsiAndPdf() {
    def src as string init ".. list-table:: T\n\n   * - a\n     - b\n\n+---+---+\n| span  |\n" +
        "+---+---+\n| a | b |\n+---+---+\n\n" +
        ".. figure:: x.png\n\n   Cap.\n\n.. note:: n\n\n.. math::\n\n   x^2\n";
    def ansiOut as string init toAnsi($src);
    testing.assertContains($ansiOut, "a | b");
    testing.assertContains($ansiOut, "Note");
    def pdfOut as bytes init doctree.renderPdf(parse($src), doctree.pdfDefaults());
    testing.assertTrue(len($pdfOut) > 500);
}

# --- unmatched start-strings ---

# A search remembers where earlier unmatched start-strings failed: searching to
# the end of the paragraph again for each takes over a minute for 12 KB of them.
func testManyUnmatchedStartStringsStayLinear() {
    for (def unit in ["*a ", "**a ", "``a ", "`a ", ":sub:`a ", "_`a "]) {
        def kids as list of doctree.Node init inlineNodes(strings.replicate($unit, 4000), 1, 0);
        testing.assertTrue(len($kids) > 4000);
    }
}

# A start-string followed by an escape: the escaped character is content, never
# the end-string, and the walks through the text stay in step with the escapes
# (which keeps what a failed search learnt valid for later ones).
func testEscapeAfterStartStringIsContent() {
    testing.assertEqual(h("*\\* x*\n"), "<p><em>* x</em></p>");
    testing.assertEqual(h("*a b *\\* c\n"), "<p>*a b ** c</p>");
    testing.assertEqual(h("`\\` x`\n"), "<p><cite>` x</cite></p>");
    testing.assertEqual(h("*a* *b *c* **d\n"), "<p><em>a</em> <em>b *c</em> **d</p>");
}

func overSourceCap() {
    parse(strings.replicate("a", MAX_SOURCE + 1));
}

# A source over MAX_SOURCE characters is refused before it is parsed.
func testSourceCapThrows() {
    testing.assertEqual(MAX_SOURCE, 2097152);
    testing.assertThrows("overSourceCap", "limit");
}

# parseNearBudget parses `src` as if `left` nodes were left of the node budget.
func parseNearBudget(src as string, left as int) {
    parseBlocks(normalize($src), 1, 0, Nest{depth: 0, nodes: MAX_NODES - $left}, true);
}

# overBudget reports whether `src` is a "limit" error with 200 nodes left.
func overBudget(src as string) as bool {
    try {
        parseNearBudget($src, 200);
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        testing.assertContains($e.message, "nodes");
        return true;
    }
    return false;
}

# The node budget is counted while the tree is built, against what the document
# already holds: every construct stops at it, in one paragraph or block too.
func testNodeBudgetCountedWhileParsing() {
    testing.assertEqual(MAX_NODES, 100000);
    def table as string init strings.replicate("== ", 10) + "\n" +
        strings.replicate(strings.replicate("a  ", 10) + "\n", 12) + strings.replicate("== ", 10) +
        "\n";
    def grid as string init "+-+-+\n" + strings.replicate("|a|b|\n+-+-+\n", 60);
    for (def src in [
        strings.replicate("x\n\n", 120),
        strings.replicate("- x\n", 120),
        strings.replicate("*a* ", 100),
        strings.replicate("http://a ", 100),
        strings.replicate("\\a http://a ", 100),
        "- *t*\n\n  " + strings.replicate("*a* ", 100),
        "t" + strings.replicate(" : c", 60) + "\n  d\n",
        strings.replicate("-a, ", 120) + "-b  text\n",
        strings.replicate(":f: x\n", 80),
        strings.replicate("| x\n", 120),
        ".. rubric:: " + strings.replicate("*a* ", 100),
        $table,
        $grid
    ]) {
        testing.assertEqual([$src[..12], overBudget($src)], [$src[..12], true]);
    }
    testing.assertFalse(overBudget(strings.replicate("*a* ", 60)));
}

# A block nested in another counts what is around it: levels that each stay
# under the budget do not add up past it.
func testNodeBudgetHoldsAcrossLevels() {
    def src as string init "";
    for (def k in 0..5) {
        $src = $src + strings.replicate("  ", $k) + strings.replicate("*a* ", 20) + "\n\n";
    }
    testing.assertTrue(overBudget($src));
}

# wideGrid is a one-row grid table of n columns.
func wideGrid(n as int) {
    return "+" + strings.replicate("-+", $n) + "\n|" + strings.replicate("a|", $n) + "\n+" +
        strings.replicate("-+", $n) + "\n";
}

func parseMillis(src as string) {
    def t0 as time.Time init time.now();
    parse($src);
    return time.milliseconds(time.sub(time.now(), $t0));
}

# A grid table's cell scan keeps its pending corners in a heap and never queues
# one on the bottom border, so 8 times the columns take about 8 times as long
# (the pending list made it quadratic: 4000 columns took 6.9 s).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testWideGridTableLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillis(wideGrid(250));
        def big as int init parseMillis(wideGrid(2000));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "250 in {$small} ms, 2000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    testing.assertEqual(
        h("+---+---+\n| a | b |\n+---+   +\n| c |   |\n+---+---+\n"),
        "<table><tbody><tr><td>a</td><td rowspan=\"2\">b</td></tr>" +
            "<tr><td>c</td></tr></tbody></table>");
}

# normalForm checks that a reader's tree is in the M31.8 normal form, also
# after a JSON round trip, so trees read from the same text compare with ==.
func normalForm(t as doctree.Node) {
    # Positions are not content: the normal form clears them (M31.4), and the
    # JSON form keeps them.
    def plain as doctree.Node init doctree.transform($t, noPositions);
    testing.assertTrue(doctree.normalize($t) == $plain);
    def back as doctree.Node init doctree.fromJson(doctree.toJson($t));
    testing.assertTrue($back == $t);
    testing.assertTrue(doctree.normalize($back) == $plain);
}

func noPositions(n as doctree.Node) as doctree.Node {
    $n.line = 0;
    $n.col = 0;
    return $n;
}

func testNormalFormOfParsedTrees() {
    def docs as list of string init [
        "Title\n=====\n\nSome *emphasis*, **strong**, ``code`` and `a <https://x.dev>`_.\n",
        "- one\n- two\n\n  - nested\n\n#. a\n#. b\n",
        "term\n   definition\n\n.. note::\n\n   An admonition.\n\n::\n\n   literal\n",
        "Text [#]_ and [CIT]_.\n\n.. [#] A note.\n\n.. [CIT] A citation.\n",
        "| line one\n| line two\n\n.. code:: python\n\n   x = 1\n\n----\n\nEnd.\n",
        "=====  =====\nA      B\n=====  =====\n1      2\n=====  =====\n"
    ];
    for (def src in $docs) {
        normalForm(parse($src));
    }
}

# --- maths and underline (M31.3) ---

# The role and the directive read into the maths kinds, the TeX source as
# written; the directive's options reach the first node.
func testMathReadsIntoMathKinds() {
    def doc as doctree.Node init parse(
        "See :math:`\\alpha_1`.\n\n.. math:: a\n   :class: big\n\n   b\n");
    testing.assertEqual($doc.children[0].children[1].kind, "math_inline");
    testing.assertEqual($doc.children[0].children[1].text, "\\alpha_1");
    testing.assertEqual($doc.children[1].kind, "math");
    testing.assertEqual($doc.children[1].text, "a");
    testing.assertEqual($doc.children[1].attrs, {"class": "big"});
    testing.assertEqual($doc.children[2].kind, "math");
    testing.assertEqual($doc.children[2].text, "b");
}

# --- toc and ref (M31.25) ---
use json;

# `.. contents::` over the whole document is a toc, `:depth:` counted from the
# first section's level; `:local:` keeps the topic of links it was.
func testContentsIsAToc() {
    def doc as doctree.Node init parse(
        "Title\n=====\n\n.. contents:: In here\n   :depth: 2\n   :class: side\n\nOne\n---\n\n" +
            "Sub\n~~~\n");
    def toc as doctree.Node init $doc.children[1];
    testing.assertEqual($toc.kind, "toc");
    testing.assertEqual($toc.title, "In here");
    testing.assertEqual($toc.attrs, {"class": "side", "depth": "3"});
    testing.assertEqual(json.asInt(doctree.toJson($doc), "/doctree"), 2);
    def all as doctree.Node init parse(".. contents::\n\nA\n=\n");
    testing.assertEqual($all.children[0].attrs, {});
    def local as doctree.Node init parse("A\n=\n\n.. contents::\n   :local:\n\nB\n-\n");
    testing.assertEqual($local.children[1].kind, "topic");
}

# --- source positions (M31.4) ---

# The inline kinds, which carry no position.
def const POS_INLINE as list of string init [
    "text",
    "codespan",
    "strong",
    "emphasis",
    "strikethrough",
    "highlight",
    "subscript",
    "superscript",
    "link",
    "image",
    "line_break",
    "html_inline",
    "footnote_ref",
    "citation_ref",
    "span",
    "cite",
    "abbr",
    "math_inline",
    "underline",
    "ref"
];

# positions lists every non-inline node under `n` as `kind line:col`, in
# document order.
func positions(n as doctree.Node) as list of string {
    def out as list of string init [];
    for (def c in $n.children) {
        if (lists.contains(POS_INLINE, $c.kind)) {
            continue;
        }
        $out[] = $c.kind + " {$c.line}:{$c.col}";
        for (def p in positions($c)) {
            $out[] = $p;
        }
    }
    return $out;
}

def const POS_SRC as string init '=====
Title
=====

Sub
---

:Author: Ada Lovelace
:Authors: A; B
:Date: 2026-12-09
:Version: 1.0

Para [1]_.

- item one

  more

  * nested

term
   definition

    quoted

    -- Someone

| line one
|    indented

.. note:: Note text

   Body para.

+----+----+
| a  | b  |
+----+----+

=== ===
x   y
=== ===

Lit::

    code

-a  option

.. [1] The note.
';

# Every block kind starts where its first character is: a field's or an
# option's body where its text starts, a table row and cell at the cell's
# first column, a line at its `|`.
func testBlockPositions() {
    testing.assertEqual(
        positions(parse(POS_SRC)),
        [
            "heading 1:1",
            "paragraph 5:1",
            "definition_list 8:1",
            "def_term 8:1",
            "def_desc 8:10",
            "def_term 9:1",
            "def_desc 9:11",
            "def_term 10:1",
            "def_desc 10:8",
            "def_term 11:1",
            "def_desc 11:11",
            "paragraph 13:1",
            "list 15:1",
            "item 15:1",
            "paragraph 15:3",
            "paragraph 17:3",
            "list 19:3",
            "item 19:3",
            "definition_list 21:1",
            "def_term 21:1",
            "def_desc 22:4",
            "paragraph 22:4",
            "quote 24:5",
            "paragraph 24:5",
            "paragraph 26:5",
            "line_block 28:1",
            "line 28:1",
            "line_block 29:1",
            "line 29:1",
            "admonition 31:1",
            "paragraph 31:4",
            "paragraph 33:4",
            "table 35:1",
            "row 36:2",
            "cell 36:2",
            "cell 36:7",
            "table 39:1",
            "row 40:1",
            "cell 40:1",
            "cell 40:5",
            "paragraph 43:1",
            "code 45:5",
            "definition_list 47:1",
            "def_term 47:1",
            "def_desc 47:5",
            "footnote 49:1",
            "paragraph 49:8"
        ]);
}

# A footnote or citation keeps its source line in `line`, not `level` (which
# 0.29.0 used), so the tree writes as JSON version 2; a version 1 document of
# 0.29.0 with the line in `level` still reads.
func testNoteLineIsAPosition() {
    def doc as doctree.Node init parse("Text [1]_ [C]_.\n\n.. [1] One.\n.. [C] Two.\n");
    testing.assertEqual($doc.children[1].kind, "footnote");
    testing.assertEqual($doc.children[1].level, 0);
    testing.assertEqual($doc.children[1].line, 3);
    testing.assertEqual($doc.children[2].kind, "citation");
    testing.assertEqual($doc.children[2].line, 4);
    def v as json.Value init doctree.toJson($doc);
    testing.assertEqual(json.asInt($v, "/doctree"), 2);
    testing.assertTrue(doctree.fromJson($v) == $doc);
    def old as doctree.Node init doctree.fromJson(json.decode(
        '{"doctree":1,"root":{"kind":"document","children":[{"kind":"footnote","level":3,' +
            '"attrs":{"label":"1"},"children":[{"kind":"paragraph","children":[{"kind":"text",' +
            '"text":"One."}]}]}]}}'));
    testing.assertEqual($old.children[0].level, 3);
    # A duplicate citation is still reported on its line.
    def ds as list of Diagnostic init check(".. [C] One.\n\n.. [C] Two.\n");
    testing.assertEqual($ds[0].line, 3);
}

# Content parsed on its own (a directive's body, a cell) is placed where it
# sits in the source.
func testNestedPositions() {
    testing.assertEqual(
        positions(parse("- item\n\n  .. note::\n\n     Inside.\n\n     - deep\n")),
        [
            "list 1:1",
            "item 1:1",
            "paragraph 1:3",
            "admonition 3:3",
            "paragraph 5:6",
            "list 7:6",
            "item 7:6"
        ]);
    testing.assertEqual(
        positions(parse("+----+\n| - a|\n|    |\n| - b|\n+----+\n")),
        ["table 1:1", "row 2:2", "cell 2:2", "list 2:3", "item 2:3", "item 4:3"]);
}

# --- metadata (M31.2) ---

# The promoted title and subtitle and the docinfo fields fill the root's
# meta; docinfo keeps working as before.
func testMetaFromTitleAndDocinfo() {
    def doc as doctree.Node init parse(POS_SRC);
    testing.assertEqual($doc.meta.title, "Title");
    testing.assertEqual($doc.meta.subtitle, "Sub");
    testing.assertEqual($doc.meta.authors, ["Ada Lovelace", "A", "B"]);
    testing.assertEqual($doc.meta.date, "2026-12-09");
    testing.assertEqual($doc.meta.extra, {"version": "1.0"});
    testing.assertEqual(docinfo($doc)["author"], "Ada Lovelace");
    # A list of authors, keywords split at commas; no promoted title, none.
    def late as doctree.Node init parse(
        "Text\n\n:Authors: - Ada\n          - Bob\n:Keywords: x, y\n\nMore.\n");
    testing.assertEqual($late.meta.title, "");
    testing.assertEqual(len($late.meta.authors), 0);
    def o as Options;
    $o.noTitlePromotion = true;
    testing.assertEqual(parse("Title\n=====\n\nText.\n", $o).meta.title, "");
    def top as doctree.Node init parse("Title\n=====\n\n:Authors: - Ada\n          - Bob\n" +
        ":Keywords: x, y\n");
    testing.assertEqual($top.meta.authors, ["Ada", "Bob"]);
    testing.assertEqual($top.meta.keywords, ["x", "y"]);
}

# The metadata reaches a standalone HTML page and the PDF Info dictionary.
func testMetaReachesHtmlAndPdf() {
    def doc as doctree.Node init parse("Title\n=====\n\n:Author: Ada\n\nText.\n");
    def h as doctree.HtmlOptions;
    $h.standalone = true;
    def page as string init doctree.renderHtml($doc, $h);
    testing.assertContains($page, "<title>Title</title><meta name=\"author\" content=\"Ada\">");
    def info as map of string to string init
        doctree.layoutPdf($doc, doctree.pdfDefaults()).doc.info;
    testing.assertEqual($info["Title"], "Title");
    testing.assertEqual($info["Author"], "Ada");
}

# --- writing reStructuredText (M31.5) ---

# A Node literal names every field (the overlay runs as a module that does
# not ship with Jennifer): the metadata of a node that has none.
def const TW_META as doctree.Meta init doctree.Meta{
    title: "",
    subtitle: "",
    authors: [],
    date: "",
    lang: "",
    keywords: [],
    extra: {}
};
import "./markdown.j" as markdown;

# Sources whose trees the writer must write back as themselves: the normal
# form corpus above and the other blocks, directives and roles `parse` reads.
def const TW_SAMPLES as list of string init [
    "Title\n=====\n\nSome *emphasis*, **strong**, ``code`` and `a <https://x.dev>`_.\n",
    "- one\n- two\n\n  - nested\n\n#. a\n#. b\n",
    "term\n   definition\n\n.. note::\n\n   An admonition.\n\n::\n\n   literal\n",
    "Text [#]_ and [CIT]_.\n\n.. [#] A note.\n\n.. [CIT] A citation.\n",
    "| line one\n| line two\n\n.. code:: python\n\n   x = 1\n\n----\n\nEnd.\n",
    "=====  =====\nA      B\n=====  =====\n1      2\n=====  =====\n",
    "Doc Title\n=========\n\nSubtitle\n--------\n\n:Author: Ada\n:Version: 1\n\nSection\n" +
        "~~~~~~~\n\n" +
        "Para :sub:`x` :abbr:`HTML (Hyper)` `cite` :math:`x^2` H\\ :sup:`2`\\ O.\n\n" +
        "a. alpha\nb. beta\n\nii. two\niii. three\n\n- one\n\n  para two\n\n- two\n\n" +
        "term : classifier\n   def one\n\n   def two\n",
    ".. admonition:: Custom Title\n\n   Body.\n\n.. warning:: Inline body.\n\n" +
        ".. image:: pic.png\n   :alt: Alt\n   :width: 10px\n\n" +
        ".. figure:: fig.png\n   :figclass: wide\n\n   Caption *x*.\n\n   Legend.\n\n" +
        ".. topic:: Topic T\n\n   Topic body.\n\n" +
        ".. sidebar:: S\n\n   Side.\n\n.. rubric:: Rub\n\n.. container:: c1 c2\n\n" +
        "   In container.\n\n" +
        ".. math::\n\n   a = b\n\n.. raw:: html\n\n   <b>x</b>\n\n.. code::\n\n   no lang\n",
    "+-----+-----+\n| a   | b   |\n+=====+=====+\n| 1   | two |\n|     |     |\n|     | x   |\n" +
        "+-----+-----+\n\n" +
        "| one\n|     nested\n| back\n\n:Field: value\n:Other: more\n\n- a\n\n..\n\n    quote\n\n" +
        "    -- Who\n\n" +
        "Text [1]_ and `link <http://x.y>`__ and *a*\\ b.\n\n.. [1] Note.\n",
    "A\n=\n\nB\n=\n\nb1\n--\n\n.. contents:: Contents\n   :depth: 2\n\n.. epigraph::\n\n" +
        "   Words.\n\n   -- Author\n\n" +
        "Escapes \\*not\\* and \\`x\\` and a_b and \\|s\\| and 3. and x::\n\n.. compound::\n\n" +
        "   Part.\n",
    ".. note::\n   :class: extra\n\n   Note.\n\n.. figure:: f.png\n   :figwidth: 50%\n" +
        "   :height: 3em\n   :class: pic\n\n.. rubric:: R\n   :class: rc\n\n" +
        ".. math::\n   :class: m\n\n   x\n",
    # Targets (an id on the next block), class directives, option lists (M32.11).
    ".. _c1:\n\n.. code:: py\n   :class: hl\n\n   x\n\n.. _l1:\n\n.. class:: lc\n\n- a\n- b\n\n" +
        ".. _d1:\n\nterm\n   def\n\n.. _t1:\n\n.. class:: tc\n\n=====  =====\nA      B\n" +
        "=====  =====\n1      2\n=====  =====\n\n.. _q1:\n\n..\n\n    A quote.\n\n" +
        ".. _a1:\n\n.. note::\n\n   Note.\n\n.. _h1:\n\n.. class:: hc\n\n.. raw:: html\n\n" +
        "   <i>x</i>\n\n.. _lb1:\n\n.. class:: lbc\n\n| line\n\n.. class:: fc\n\n" +
        ".. [1] Note [1]_.\n\n.. class:: cc\n\n.. [CIT2] Cite [CIT2]_.\n\n.. _f1:\n\n" +
        ".. figure:: f.png\n\n   Cap.\n\n.. _tp1:\n\n.. topic:: T\n\n   Body.\n\n" +
        ".. _r1:\n\n.. rubric:: R\n\n.. _ct1:\n\n.. container:: k\n\n   In.\n\n" +
        ".. _m1:\n\n.. math::\n\n   y\n\n-a  all\n-b  bold\n",
    "see _`in line` now\n\n.. image:: a.png\n   :target: http://x.dev\n   :alt: z\n",
    ".. list-table:: Cap\n   :header-rows: 1\n\n   * - a\n     - b\n   * - c\n\n       d\n     - e\n",
    "A\n=\n\n.. contents::\n   :local:\n\nB\n-\n\nC\n~\n",
    ".. figure:: a.png\n   :target: http://x.dev\n\n   Cap.\n",
    "a [*]_ b [*]_ c [2]_\n\n.. [*] one\n.. [*] two\n.. [2] three\n"
];

func twTree(src as string) as doctree.Node {
    return doctree.normalize(parse($src));
}

func twDefault() as WriteOptions {
    def o as WriteOptions;
    return $o;
}

func twBack(t as doctree.Node, o as WriteOptions) as doctree.Node {
    return twTree(write($t, $o));
}

func twNode(kind as string, kids as list of doctree.Node) as doctree.Node {
    return doctree.Node{
        kind: $kind,
        children: $kids,
        level: 0,
        text: "",
        lang: "",
        ordered: false,
        url: "",
        title: "",
        align: "",
        attrs: {},
        line: 0,
        col: 0,
        meta: TW_META
    };
}

func twText(s as string) as doctree.Node {
    return doctree.Node{
        kind: "text",
        text: $s,
        level: 0,
        lang: "",
        ordered: false,
        url: "",
        title: "",
        align: "",
        attrs: {},
        children: [],
        line: 0,
        col: 0,
        meta: TW_META
    };
}

func twPara(kids as list of doctree.Node) as doctree.Node {
    return twNode("document", [twNode("paragraph", $kids)]);
}

func twRefusal(t as doctree.Node) as string {
    try {
        write($t, twDefault());
    } catch (e) {
        testing.assertEqual($e.kind, "doctree");
        return $e.message;
    }
    return "";
}

# Every sample reads back as itself, with the options set either way.
func testWriteRoundTripsSamples() {
    def alt as WriteOptions init twDefault();
    $alt.width = 10;
    $alt.bullet = "*";
    $alt.headingChars = "#*=-^~+";
    for (def src in TW_SAMPLES) {
        def t as doctree.Node init twTree($src);
        testing.assertTrue(twBack($t, twDefault()) == $t);
        testing.assertTrue(twBack($t, $alt) == $t);
    }
}

# A Markdown tree that reST can express reads back holding all of it; what the
# reader adds of its own (section ids, the title's class and metadata, a
# table's header rows, a code block without its info) is allowed.
func testWriteMarkdownTree() {
    def t as doctree.Node init doctree.normalize(markdown.parse(
        "# T\n\nSome *x* and `c` and [l](http://a.b).\n\n## A\n\n- a\n- b\n\n```go\nx\n```\n\n" +
            "| a | b |\n|---|---|\n| 1 | 2 |\n\n## B\n\n> q\n"));
    def back as doctree.Node init twBack($t, twDefault());
    testing.assertEqual(doctree.difference($t, $back), "");
    testing.assertEqual($back.meta.title, "T");
}

# Text that markup could take reads back as text: the markup characters, an
# enumerator, a field or an adornment at a line's start, `::` at its end.
func testWriteEscapesText() {
    def punct as list of string init strings.chars('!"#$%&()*+,-./:;<=>?@[\]^_`{|}~' + "'");
    def texts as list of string init [
        "1. not",
        "a. not",
        "iv) not",
        "- not",
        ":f: not",
        ".. not",
        "__ not",
        "| not",
        ">>> not",
        "a::",
        "name_ ref",
        "[1]_",
        "|s|",
        ":r:`x`",
        "+--+"
    ];
    for (def c in $punct) {
        $texts[] = $c + "x";
        $texts[] = "a" + $c + "b " + $c + " c" + $c + "d";
    }
    for (def s in $texts) {
        def h as doctree.Node init twNode("heading", [twText($s)]);
        $h.level = 1;
        for (def d in [
            twPara([twText($s)]),
            twPara([twText("a "), twNode("emphasis", [twText($s)]), twText(" b")]),
            twNode("document", [$h])
        ]) {
            def t as doctree.Node init doctree.normalize($d);
            testing.assertEqual(doctree.difference($t, twBack($t, twDefault())), "");
        }
    }
    testing.assertEqual(
        write(twPara([twText("a"), twNode("emphasis", [twText("b")]), twText("c")]), twDefault()),
        "a\\ *b*\\ c\n");
}

# What reST cannot express is refused, naming the node.
func testWriteRefusals() {
    testing.assertEqual(
        twRefusal(twPara([twNode("strikethrough", [twText("x")])])),
        "rst.write: /root/children/0/children/0: rst has no strikethrough (onLoss \"refuse\")");
    def para as doctree.Node init twNode("paragraph", [twText("x")]);
    def nested as doctree.Node init twPara([twNode("emphasis", [twNode("strong", [twText("x")])])]);
    def cases as map of string to doctree.Node init {
        "a line end, tab or form feed": twPara([twText("a\tb")]),
        "rst has no strong": $nested,
        "an emphasis of plain text": twPara([twNode("emphasis", [twText("x ")])]),
        "a cite of plain text": twPara([twNode("cite", [twText(" x")])]),
        "an abbreviation of plain text": twPara([twNode("abbr", [twText("a (b)")])]),
        "a literal without spaces": twPara([
            twText("a "),
            doctree.Node{
                kind: "codespan",
                text: " x",
                level: 0,
                lang: "",
                ordered: false,
                url: "",
                title: "",
                align: "",
                attrs: {},
                children: [],
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "math role cannot hold": twPara([
            doctree.Node{
                kind: "math_inline",
                text: "a` b",
                level: 0,
                lang: "",
                ordered: false,
                url: "",
                title: "",
                align: "",
                attrs: {},
                children: [],
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "a link of plain text": twPara([
            doctree.Node{
                kind: "link",
                url: "a b",
                children: [twText("x")],
                level: 0,
                text: "",
                lang: "",
                ordered: false,
                title: "",
                align: "",
                attrs: {},
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "a footnote has a number of its own": twPara([
            doctree.Node{
                kind: "footnote_ref",
                text: "a b",
                level: 0,
                lang: "",
                ordered: false,
                url: "",
                title: "",
                align: "",
                attrs: {},
                children: [],
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "cannot start or end with white space but a space": twPara([twText("\u00a0x")]),
        "one repeated punctuation character": twPara([twText("\\\\")]),
        "section titles at the top level only": twNode(
            "document",
            [
                twNode(
                    "quote",
                    [
                        doctree.Node{
                            kind: "heading",
                            level: 1,
                            children: [twText("x")],
                            text: "",
                            lang: "",
                            ordered: false,
                            url: "",
                            title: "",
                            align: "",
                            attrs: {},
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "code block's text": twNode(
            "document",
            [
                doctree.Node{
                    kind: "code",
                    text: "  x",
                    level: 0,
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "language in lowercase": twNode(
            "document",
            [
                doctree.Node{
                    kind: "code",
                    lang: "Go",
                    text: "x",
                    level: 0,
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "math directive cannot hold": twNode(
            "document",
            [
                doctree.Node{
                    kind: "math",
                    text: "a\n\nb",
                    level: 0,
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "raw directive cannot keep": twNode(
            "document",
            [
                doctree.Node{
                    kind: "html_block",
                    text: "  <b>",
                    level: 0,
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "transitions at the top level only": twNode(
            "document",
            [
                twNode(
                    "quote",
                    [
                        doctree.Node{
                            kind: "thematic_break",
                            level: 0,
                            text: "",
                            lang: "",
                            ordered: false,
                            url: "",
                            title: "",
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "this enumerator has no reST form": twNode(
            "document",
            [
                doctree.Node{
                    kind: "list",
                    ordered: true,
                    attrs: {"enumtype": "a", "start": "27"},
                    children: [twNode("item", [twText("x")])],
                    level: 0,
                    text: "",
                    lang: "",
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a term is one line": twNode(
            "document",
            [
                twNode(
                    "definition_list",
                    [twNode("def_term", [twText(" ")]), twNode("def_desc", [twText("d")])])
            ]),
        "class directive's class reads back changed": twNode(
            "document",
            [
                doctree.Node{
                    kind: "definition_list",
                    attrs: {"class": "x X"},
                    children: [
                        twNode("def_term", [twText("t")]),
                        twNode("def_desc", [twText("d")])
                    ],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a class directive's class reads back": twNode(
            "document",
            [
                doctree.Node{
                    kind: "quote",
                    attrs: {"class": "fancy Not"},
                    children: [$para],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a line of a line block": twNode(
            "document",
            [twNode("line_block", [twNode("line", [twText("\u00a0x")])])]),
        "a reST table needs a row": twNode("document", [twNode("table", [])]),
        "header rows leave no body row": twNode(
            "document",
            [
                doctree.Node{
                    kind: "table",
                    attrs: {"headerRows": "1"},
                    children: [twNode("row", [twNode("cell", [twText("a")])])],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "has the first row's cells": twNode(
            "document",
            [twNode("table", [twNode("row", [twNode("cell", [])]), twNode("row", [])])]),
        "a section title is one line": twNode(
            "document",
            [
                doctree.Node{
                    kind: "heading",
                    level: 1,
                    children: [twText("x ")],
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "this admonition's kind and title": twNode(
            "document",
            [
                doctree.Node{
                    kind: "admonition",
                    lang: "x",
                    title: "Y",
                    children: [$para],
                    level: 0,
                    text: "",
                    ordered: false,
                    url: "",
                    align: "",
                    attrs: {},
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a topic with a one-line title": twNode(
            "document",
            [
                doctree.Node{
                    kind: "topic",
                    children: [$para],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a rubric of one line": twNode("document", [twNode("rubric", [])]),
        "a container's class reads back changed": twNode(
            "document",
            [
                doctree.Node{
                    kind: "container",
                    attrs: {"class": "A_b"},
                    children: [$para],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a directive's class reads back changed": twNode(
            "document",
            [
                doctree.Node{
                    kind: "rubric",
                    attrs: {"class": "A_b"},
                    children: [twText("r")],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a figure directive opens with its image": twNode(
            "document",
            [twNode("figure", [twNode("caption", [twText("c")])])]),
        "an image of a URL without spaces": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "a b",
                            text: "x",
                            level: 0,
                            lang: "",
                            ordered: false,
                            title: "",
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "an image's alt text": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "a",
                            text: " x",
                            level: 0,
                            lang: "",
                            ordered: false,
                            title: "",
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "an image's width, height and class only": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "a",
                            text: "a",
                            attrs: {"class": "A_b"},
                            level: 0,
                            lang: "",
                            ordered: false,
                            title: "",
                            align: "",
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "a figure directive cannot carry the attribute": twNode(
            "document",
            [
                doctree.Node{
                    kind: "figure",
                    attrs: {"class": "A_b"},
                    children: [
                        doctree.Node{
                            kind: "image",
                            url: "u",
                            text: "u",
                            level: 0,
                            lang: "",
                            ordered: false,
                            title: "",
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "an image, a caption and a legend": twNode(
            "document",
            [
                twNode(
                    "figure",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "u",
                            text: "u",
                            level: 0,
                            lang: "",
                            ordered: false,
                            title: "",
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        },
                        $para
                    ])
            ]),
        "a container with content": twNode("document", [twNode("container", [])]),
        "a contents list with a one-line title": twNode(
            "document",
            [
                doctree.Node{
                    kind: "toc",
                    title: "a\nb",
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    align: "",
                    attrs: {},
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "an id that is a target's name": twNode(
            "document",
            [
                doctree.Node{
                    kind: "paragraph",
                    attrs: {"id": "X"},
                    children: [twText("p")],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "rst writes a span of class target": twPara([
            doctree.Node{
                kind: "span",
                attrs: {"class": "x"},
                children: [twText("s")],
                level: 0,
                text: "",
                lang: "",
                ordered: false,
                url: "",
                title: "",
                align: "",
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "has no attribute \"task\" on an item": twNode(
            "document",
            [
                twNode(
                    "list",
                    [
                        doctree.Node{
                            kind: "item",
                            attrs: {"task": "true"},
                            children: [twText("x")],
                            level: 0,
                            text: "",
                            lang: "",
                            ordered: false,
                            url: "",
                            title: "",
                            align: "",
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "rst reads the first section title as level 1": twNode(
            "document",
            [
                doctree.Node{
                    kind: "heading",
                    level: 2,
                    children: [twText("x")],
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    attrs: {},
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ])
    };
    for (def want in $cases) {
        def got as string init twRefusal(doctree.normalize($cases[$want]));
        if (not strings.contains($got, $want)) {
            testing.assertEqual($got, $want);
        }
    }
}

# A doctest block writes back as one: its lines, ended by a blank line.
func testWriteDoctestBlock() {
    testing.assertEqual(write(twTree(">>> x\n"), twDefault()), ">>> x\n");
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    for (def src in [
        ">>> x\n",
        ">>>\n",
        ">>> 1 + 1\n2\n>>> print('a')\na\n... b\n",
        "Text.\n\n>>> a = 1\n>>> a\n1\n\nAfter.\n",
        "- >>> b\n  2\n\n- x\n\n  >>> c\n\n     quoted\n\n.. note::\n\n   >>> d\n\nterm\n   >>> e\n"
    ]) {
        def t as doctree.Node init twTree($src);
        testing.assertTrue(twBack($t, twDefault()) == $t);
        testing.assertEqual(write($t, $drop), write($t, twDefault()));
    }
}

# What a doctest block cannot hold is refused, and left out under "drop".
func testWriteDoctestRefusals() {
    def cases as map of string to string init {
        "lang": ": rst writes a doctest block as pycon code with no other attribute",
        "attr": ": rst writes a doctest block as pycon code with no other attribute",
        "x\n>>> y": "/text: a doctest block's text starts with \">>> \"",
        ">>>x": "/text: a doctest block's text starts with \">>> \"",
        ">>> a\n\n>>> b": "/text: a doctest block cannot hold a blank line",
        ">>> a\n": "/text: rst cannot keep this code block's text as written"
    };
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    for (def k in $cases) {
        def t as doctree.Node init twTree(">>> x\n");
        if ($k == "lang") {
            $t.children[0].lang = "python";
        } elseif ($k == "attr") {
            $t.children[0].attrs["info"] = "pycon";
        } else {
            $t.children[0].text = $k;
        }
        testing.assertEqual(
            twRefusal($t),
            "rst.write: /root/children/0" + $cases[$k] + " (onLoss \"refuse\")");
        testing.assertEqual(write($t, $drop), "");
    }
}

# Shapes the reader builds write back as themselves: lists in a row, a lone
# image as an item's or definition's body, a paragraph of one backslash.
func testWriteReaderShapes() {
    for (def src in [
        "- a\n\n* b\n",
        "1. a\n\n..\n\n2. b\n",
        "a\n  b\n\n..\n\nc\n  d\n",
        "x\n\n:a: b\n\n..\n\n:c: d\n",
        "- a\n\n  - b\n\n  * c\n",
        "- .. image:: a.png\n",
        "term\n   .. image:: a.png\n      :width: 3em\n",
        ":f: .. image:: a.png\n",
        "\\\\\n",
        "- \\\\\n"
    ]) {
        def t as doctree.Node init twTree($src);
        testing.assertTrue(twBack($t, twDefault()) == $t);
    }
    testing.assertEqual(
        twRefusal(twPara([twText("\\\\")])),
        "rst.write: /root/children/0: rst reads a line of one repeated punctuation character as " +
            "an adornment (onLoss \"refuse\")");
}

func twWriteWith(o as WriteOptions) {
    write(twPara([twText("x")]), $o);
}

func testWriteOptionsChecked() {
    for (def k in 0..5) {
        def bad as WriteOptions init twDefault();
        match ($k) {
            when 0 { $bad.width = -1; }
            when 1 { $bad.bullet = "#"; }
            when 2 { $bad.headingChars = "==-~^\"'"; }
            when 3 { $bad.headingChars = "=-~^\"'a"; }
            else { $bad.onLoss = "keep"; }
        }
        testing.assertThrowsArgs("twWriteWith", [$bad], "doctree");
    }
}

# WriteOptions declares its bullet and heading characters; an explicit ""
# is refused.
func testWriteOptionsDefaults() {
    def o as WriteOptions;
    testing.assertEqual([$o.bullet, $o.headingChars], ["-", RW_CHARS]);
    def bad as WriteOptions init $o;
    $bad.bullet = "";
    testing.assertThrowsArgs("twWriteWith", [$bad], "doctree");
    $bad = $o;
    $bad.headingChars = "";
    testing.assertThrowsArgs("twWriteWith", [$bad], "doctree");
}

# Under "drop" what reST lacks is left out; extensions (M31.9) are refused,
# dropped, or written by the caller's hook.
func twHook(n as doctree.Node) as string {
    if ($n.kind == "span") {
        return ":kbd:`" + doctree.text($n) + "`";
    }
    return ".. note:: " + doctree.text($n);
}

func testWriteDropAndExtensions() {
    def box as doctree.Node init doctree.Node{
        kind: "container",
        attrs: {"class": "x-acme-callout", "data-tone": "warm"},
        children: [twNode("paragraph", [twText("Hi")])],
        level: 0,
        text: "",
        lang: "",
        ordered: false,
        url: "",
        title: "",
        align: "",
        line: 0,
        col: 0,
        meta: TW_META
    };
    def key as doctree.Node init doctree.Node{
        kind: "span",
        attrs: {"class": "x-acme-key"},
        children: [twText("K")],
        level: 0,
        text: "",
        lang: "",
        ordered: false,
        url: "",
        title: "",
        align: "",
        line: 0,
        col: 0,
        meta: TW_META
    };
    def t as doctree.Node init twNode(
        "document",
        [
            $box,
            twNode(
                "paragraph",
                [twText("a "), $key, twNode("strikethrough", [twText("s")]), twText(" b")])
        ]);
    testing.assertEqual(
        twRefusal($t),
        "rst.write: /root/children/0: rst has no extension container (onLoss \"refuse\"; 2 more)");
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    testing.assertEqual(write($t, $o), "a  b\n");
    $o.extension = twHook;
    testing.assertEqual(write($t, $o), ".. note:: Hi\n\na :kbd:`K` b\n");
}

# The table lists what the writer writes: each kind, and each attribute it
# names, occurs in a sample that reads back as itself.
func testWriteCapsMatchWriter() {
    def seen as map of string to bool init {};
    for (def src in TW_SAMPLES) {
        $seen = twCollect(twTree($src), $seen);
    }
    def missing as list of string init [];
    for (def kind in WRITE_CAPS.kinds) {
        if (not maps.has($seen, $kind)) {
            $missing[] = $kind;
        }
        for (def a in WRITE_CAPS.kinds[$kind].attrs) {
            if (not maps.has($seen, $kind + " " + $a) and $a != "info") {
                $missing[] = $kind + " " + $a;
            }
        }
    }
    testing.assertEqual($missing, []);
}

func twCollect(n as doctree.Node, into as map of string to bool) as map of string to bool {
    $into[$n.kind] = true;
    for (def a in $n.attrs) {
        $into[$n.kind + " " + $a] = true;
    }
    for (def c in $n.children) {
        $into = twCollect($c, $into);
    }
    return $into;
}

# Options made without fields is the omitted argument.
func testOptionsOptional() {
    def src as string init "Title\n=====\n\n.. raw:: html\n\n   <b>raw</b>\n";
    def none as Options;
    testing.assertEqual(parse($src, $none), parse($src));
    testing.assertEqual(toHtml($src, $none), toHtml($src));
    def o as Options;
    $o.allowRawHtml = true;
    $o.noTitlePromotion = true;
    testing.assertContains(toHtml($src, $o), "<b>raw</b>");
    testing.assertFalse(strings.contains(toHtml($src), "<b>raw</b>"));
}

# WriteOptions.onLoss declares "refuse"; an explicit "" is refused, naming
# the values it takes.
func testWriteOnLossDefault() {
    def o as WriteOptions;
    testing.assertEqual($o.onLoss, "refuse");
    testing.assertThrowsArgs("twWriteLossy", [$o], "doctree");
    $o.onLoss = "";
    def msg as string init "";
    try {
        twWriteWith($o);
    } catch (e) {
        $msg = $e.kind + ": " + $e.message;
    }
    testing.assertEqual(
        $msg,
        "doctree: rst.write: onLoss must be \"drop\" or \"refuse\", got \"\"");
}

func twWriteLossy(o as WriteOptions) {
    write(twPara([twNode("strikethrough", [twText("x")])]), $o);
}

func twWriteBare(t as doctree.Node) {
    write($t);
}

# write's options are an optional last argument: left out, they are the
# struct made without fields (`WriteOptions{}`).
func testWriteOptionsOptional() {
    def none as WriteOptions;
    def t as doctree.Node init parse("T\n=\n\nSome *text* and **more**.\n\n- a\n- b\n");
    testing.assertEqual(write($t), write($t, $none));
    testing.assertThrowsArgs(
        "twWriteBare",
        [twPara([twNode("strikethrough", [twText("x")])])],
        "doctree");
}

# parseChecked's options are an optional last argument: left out, they are
# Options{}.
func testParseCheckedOptionsOptional() {
    def src as string init "T\n=\n\nSome *text\n\n.. unknown:: x\n";
    def none as Options;
    def bare as Result init parseChecked($src);
    testing.assertEqual($bare, parseChecked($src, $none));
    testing.assertTrue(len($bare.diags) > 0);
}

# --- what the reader misread and the writer could not write (M32.11) ---

# twShape is a tree's shape on one line: each node's kind, its fields and
# attributes, then its children in parentheses.
func twShape(n as doctree.Node) as string {
    def s as string init $n.kind;
    if ($n.text != "") {
        $s = $s + " " + json.encode($n.text);
    }
    if ($n.lang != "") {
        $s = $s + " lang=" + $n.lang;
    }
    if ($n.title != "") {
        $s = $s + " title=" + json.encode($n.title);
    }
    if ($n.url != "") {
        $s = $s + " url=" + $n.url;
    }
    if ($n.level != 0) {
        $s = $s + " level={$n.level}";
    }
    if ($n.ordered) {
        $s = $s + " ordered";
    }
    for (def k in lists.sort(maps.keys($n.attrs))) {
        $s = $s + " " + $k + "=" + json.encode($n.attrs[$k]);
    }
    if (len($n.children) > 0) {
        def kids as list of string init [];
        for (def c in $n.children) {
            $kids[] = twShape($c);
        }
        $s = $s + " (" + strings.join($kids, ", ") + ")";
    }
    return $s;
}

# Inputs the reader misread, with the trees docutils 0.23.1 builds for them
# (its pseudo-XML, less system messages, in this tree's terms). Two differ on
# purpose: docutils keeps an empty paragraph (a lone `\`) and an empty quote
# (an indented `----`, which leaves only its error), where this tree keeps
# nothing.
def const TW_DOCUTILS as map of string to string init {
    # A list item with text after its marker has a known indent: the lines
    # after it keep what they are indented past it.
    "- a::\n\n      x\n": 'document (list (item (paragraph (text "a:"), code "x" ' +
        'class="literal-block")))',
    "- ::\n\n      x\n": 'document (list (item (code "x" class="literal-block")))',
    "1. .. code:: py\n\n      x\n": 'document (list ordered (item (code "x" lang=py)))',
    "- .. image:: p.png\n     :alt: A\n": 'document (list (item (image "A" url=p.png)))',
    "- a\n\n    b\n": 'document (list (item (paragraph (text "a"), quote (paragraph (text "b")))))',
    # A section title or transition below the top level is an error and
    # leaves nothing.
    "term\n   ----\n": 'document (definition_list (def_term (text "term"), def_desc))',
    "- ----\n": "document (list (item))",
    "- Title\n  =====\n": "document (list (item))",
    "   ----\n": "document",
    "\\\n": "document",
    # Each blank-line-separated block of a math directive is a node.
    ".. math::\n\n   x^2\n\n     y\n": 'document (math "x^2", math "  y")',
    # A bullet ends a definition list rather than being its next term.
    "term\n   d\n\n- a\n   b\n": 'document (definition_list (def_term (text "term"), def_desc ' +
        '(text "d")), list (item (definition_list (def_term (text "a"), def_desc (text "b")))))',
    # Notes nested on one line are numbered apart.
    ".. [#] .. [#] * Text [#]_.\n\n                .. [#] Note.\n": 'document (footnote ' +
        'backref="footnote-reference-1" id="footnote-1" label="1" (footnote id="footnote-2" ' +
        'label="2" (list (item (text "Text ", footnote_ref "1" url=#footnote-1 ' +
        'id="footnote-reference-1", text "."))), footnote id="footnote-3" label="3" ' +
        '(paragraph (text "Note."))))',
    # A paragraph with a class keeps it in a list item; a substitution
    # definition leaves the item simple.
    "- .. class:: x\n\n  para\n": 'document (list (item (paragraph class="x" (text "para"))))',
    "- .. |s| replace:: sub\n\n  Use |s|.\n": 'document (list (item (text "Use sub.")))',
    # An escaped line end keeps the spaces before it.
    "y  \\\n": 'document (paragraph (text "y  "))'
};

def const TW_DOCUTILS_DIAGS as map of string to list of string init {
    "term\n   ----\n": ["error 2: Unexpected section title or transition."],
    "- Title\n  =====\n": ["error 1: Unexpected section title."],
    "   ----\n": ["error 1: Unexpected section title or transition."]
};

# Each row reads as docutils reads it, and writes back as itself under either
# onLoss.
func testReaderAgreesWithDocutils() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    for (def src in TW_DOCUTILS) {
        def t as doctree.Node init twTree($src);
        testing.assertEqual(
            json.encode($src) + " " + twShape($t),
            json.encode($src) + " " +
                TW_DOCUTILS[$src]);
        testing.assertTrue(twBack($t, twDefault()) == $t);
        testing.assertTrue(twBack($t, $drop) == $t);
    }
    for (def src in TW_DOCUTILS_DIAGS) {
        testing.assertEqual(diagsOf($src), TW_DOCUTILS_DIAGS[$src]);
    }
}

# twWrites is the reST `write` gives for a source's tree, which must read back
# as that tree.
func twWrites(src as string) as string {
    def t as doctree.Node init twTree($src);
    def out as string init write($t, twDefault());
    testing.assertTrue(twTree($out) == $t);
    return $out;
}

# Option lists, targets, class directives, an empty definition and a math run
# are written in the form the reader takes them from.
func testWriteOptionsTargetsClasses() {
    testing.assertEqual(twWrites("-a  all\n-x, --ex=V  both\n"), "-a  all\n\n-x, --ex=V  both\n");
    testing.assertEqual(
        twWrites("-a\n    .. note::\n\n       N\n"),
        "-a\n    .. note::\n\n       N\n");
    testing.assertEqual(twWrites(".. _t:\n\n- a\n"), ".. _t:\n\n- a\n");
    testing.assertEqual(twWrites(".. class:: x y\n\npara\n"), ".. class:: x y\n\npara\n");
    testing.assertEqual(twWrites(".. class:: x\n\n:f: v\n"), ".. class:: x\n\n:f: v\n");
    testing.assertEqual(
        twWrites("a\n\n.. _q:\n\n..\n\n   quote\n"),
        "a\n\n.. _q:\n\n..\n\n    quote\n");
    testing.assertEqual(twWrites("term\n   ----\n"), "term\n   ..\n");
    testing.assertEqual(twWrites("- a\n\n  .. _end:\n"), "- a\n\n  .. _end:\n");
    testing.assertEqual(
        twWrites(".. math::\n   :name: eq\n\n   x^2\n\n     y\n"),
        ".. _eq:\n\n.. math::\n\n   x^2\n\n     y\n");
    testing.assertEqual(twWrites("\\  x\n\ny  \\\n"), "\\  x\n\ny  \\\n");
    # An id no target gives back, a lone indented math block and an empty
    # quote have no reST form.
    def p as doctree.Node init twNode("paragraph", [twText("x")]);
    $p.attrs = {"id": "Not An Id"};
    testing.assertEqual(
        twRefusal(twNode("document", [$p])),
        "rst.write: /root/children/0/attrs/id: rst gives an id that is a target's name in " +
            "lowercase letters, digits and hyphens only (onLoss \"refuse\")");
    def m as doctree.Node init twNode("math", []);
    $m.text = "  y";
    testing.assertEqual(
        twRefusal(twNode("document", [$m])),
        "rst.write: /root/children/0/text: rst's math directive dedents this TeX (onLoss " +
            "\"refuse\")");
    testing.assertEqual(
        twRefusal(twNode("document", [twNode("quote", [])])),
        "rst.write: /root/children/0: rst has no empty quote (onLoss \"refuse\")");
    def opt as doctree.Node init twTree("-a  all\n");
    $opt.children[0].children[0].children[0].text = "a";
    testing.assertTrue(strings.contains(twRefusal($opt), "options joined by"));
}

# Under "drop" the output is read back too: it holds the tree less what was
# left out. Dropping the emphasis (which reST cannot nest) leaves text that
# opens with a bullet, which a write that left it out unchecked wrote
# unescaped, reading back as a list.
func testWriteDropReadsBack() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def bad as doctree.Node init twNode("codespan", []);
    $bad.text = " x";
    def t as doctree.Node init twPara([$bad, twText("- y")]);
    def out as string init write($t, $drop);
    testing.assertEqual($out, "\\- y\n");
    testing.assertEqual(twShape(twTree($out)), 'document (paragraph (text "- y"))');
    # A section title dropped from a quote leaves the quote empty, which goes
    # too; a list loses only the item reST has no enumerator for.
    def h as doctree.Node init twNode("heading", [twText("T")]);
    $h.level = 1;
    def q as doctree.Node init twNode(
        "document",
        [twNode("quote", [$h]), twNode("paragraph", [twText("after")])]);
    testing.assertEqual(write($q, $drop), "after\n");
    def items as list of doctree.Node init [];
    for (def k in 0..27) {
        $items[] = twNode("item", [twText("i")]);
    }
    def l as doctree.Node init twNode("list", $items);
    $l.ordered = true;
    $l.attrs = {"enumtype": "a"};
    def back as doctree.Node init twTree(write(twNode("document", [$l]), $drop));
    testing.assertEqual(len($back.children[0].children), 26);
}

# The fuzz: 53 fragments of reST, each nested up to three deep in list items,
# enumerated items, quotes and definitions, one to three to a document. A tree
# `parse` builds writes back as itself, so no write of one is refused, under
# either onLoss. RST_FUZZ sets the documents per seed (default 40; the M32.11
# measure ran 1,500 on each of the 8 seeds).
def const TW_FUZZ as list of string init [
    "Plain text here.",
    "Some *emph*, **strong** and ``code``.",
    "a::\n\n   literal",
    "::\n\n   literal",
    ".. code:: py\n\n   x = 1",
    ".. code::\n\n   plain",
    ".. image:: pic.png\n   :alt: Alt\n   :width: 10px",
    ".. image:: p.png",
    ".. note::\n\n   Noted.",
    ".. admonition:: Custom\n\n   Body.",
    "-a  all\n-b  bold",
    "--long=VAL  a long option\n-x, --ex  both",
    ".. _t:\n\n- a",
    ".. _t2:\n\npara",
    ".. class:: x\n\npara",
    ".. class:: y\n\n- item",
    "----",
    "Title\n=====",
    "\\",
    ".. math::\n\n   x^2\n\n     y",
    ".. math::\n\n   a = b",
    "| line a\n| line b",
    "term\n   def",
    "term : cls\n   def",
    ":field: value",
    ">>> 1 + 1\n2",
    "1. one\n2. two",
    "#. auto",
    "a) alpha",
    "+---+---+\n| a | b |\n+===+===+\n| 1 | 2 |\n+---+---+",
    "===  ===\nA    B\n===  ===\n1    2\n===  ===",
    ".. topic:: T\n\n   Body.",
    ".. sidebar:: S\n\n   Side.",
    ".. rubric:: R",
    ".. container:: c\n\n   In.",
    ".. epigraph::\n\n   Words.\n\n   -- A",
    "Text [#]_.\n\n.. [#] Note.",
    "See [CIT]_.\n\n.. [CIT] Cite.",
    "A `link <https://x.dev>`_ here.",
    ":sub:`x` and :sup:`y`.",
    ".. figure:: f.png\n\n   Cap.",
    ".. raw:: html\n\n   <b>x</b>",
    ".. compound::\n\n   Part.",
    "..\n   a comment",
    ".. |s| replace:: sub\n\nUse |s|.",
    ".. code:: py\n   :class: hl\n\n   x",
    ".. note::\n   :class: extra\n\n   N.",
    ".. _t3:\n\n.. note::\n\n   N.",
    ".. _t4:\n\nterm\n   def",
    ".. class:: z\n\n| line",
    "Inline :math:`x^2` math.",
    ".. math::\n   :name: eq\n\n   e = mc^2",
    "x\n\n    quoted"
];

def struct TwFuzz {
    seed as int,
    text as string
};

func twFuzzNext(seed as int) as int {
    return ($seed * 1103515245 + 12345) % 2147483648;
}

func twFuzzIndent(s as string, pad as string) as string {
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if ($line == "") {
            $out[] = "";
        } else {
            $out[] = $pad + $line;
        }
    }
    return strings.join($out, "\n");
}

# twFuzzWrap nests a fragment `depth` times.
func twFuzzWrap(st as TwFuzz, depth as int) as TwFuzz {
    for (def d in 0..$depth) {
        $st.seed = twFuzzNext($st.seed);
        def body as string init $st.text;
        match (($st.seed // 65536) % 4) {
            when 0 { $st.text = "- " + twFuzzIndent($body, "  ")[2..]; }
            when 1 { $st.text = "1. " + twFuzzIndent($body, "   ")[3..]; }
            when 2 { $st.text = "Quote:\n\n" + twFuzzIndent($body, "    "); }
            when 3 { $st.text = "term\n" + twFuzzIndent($body, "   "); }
        }
    }
    return $st;
}

# twFuzzDocs is `n` documents from `seed`.
func twFuzzDocs(seed as int, n as int) as list of string {
    def out as list of string init [];
    def st as TwFuzz init TwFuzz{seed: $seed, text: ""};
    for (def r in 0..$n) {
        $st.seed = twFuzzNext($st.seed);
        def parts as list of string init [];
        for (def j in 0..1 + ($st.seed // 65536) % 3) {
            $st.seed = twFuzzNext($st.seed);
            $st.text = TW_FUZZ[($st.seed // 65536) % len(TW_FUZZ)];
            $st.seed = twFuzzNext($st.seed);
            $st = twFuzzWrap($st, ($st.seed // 65536) % 4);
            $parts[] = $st.text;
        }
        $out[] = strings.join($parts, "\n\n") + "\n";
    }
    return $out;
}

# twFuzzProblem is why a fuzz tree does not write back as itself, or "".
func twFuzzProblem(t as doctree.Node, o as WriteOptions) as string {
    try {
        if (twBack($t, $o) != $t) {
            return "reads back changed";
        }
    } catch (e) {
        return $e.message;
    }
    return "";
}

func testWriteFuzzRoundTrips() {
    def per as int init 40;
    if (os.hasEnv("RST_FUZZ")) {
        $per = convert.toInt(os.getEnv("RST_FUZZ"));
    }
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def refused as list of string init [];
    for (def seed in 1..9) {
        for (def src in twFuzzDocs($seed, $per)) {
            def t as doctree.Node init twTree($src);
            def p as string init twFuzzProblem($t, twDefault()) + twFuzzProblem($t, $drop);
            if ($p != "") {
                $refused[] = json.encode($src) + ": " + $p;
            }
        }
    }
    testing.assertEqual($refused, []);
}

# rtTextRef is rwText as it was before M32.9, one character at a time: the
# reference the regex passes must equal.
func rtTextRef(s as string, term as bool) as string {
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def out as list of string init [];
    for (def k in 0..$n) {
        def c as string init $cs[$k];
        if ($c == "\\" or $c == "*" or $c == "`" or $c == "_" or $c == "|" or
            ($term and $c == ":")) {
            $out[] = "\\" + $c;
        } elseif ($c == " " and $k > 0 and $k + 1 < $n and $cs[$k - 1] != " " and
            regex.matches('^[\pL\pN]$', $cs[$k + 1])) {
            $out[] = RW_BREAK;
        } else {
            $out[] = $c;
        }
    }
    return strings.join($out, "");
}

func testWriteTextMatchesCharWalk() {
    def abc as list of string init strings.chars('\*`_|:' + " a7é -");
    def texts as list of string init [""];
    for (def a in $abc) {
        $texts[] = $a;
        for (def b in $abc) {
            $texts[] = $a + $b;
            for (def c in $abc) {
                $texts[] = $a + $b + $c;
                for (def d in [" ", "a"]) {
                    $texts[] = $a + $b + $c + $d;
                }
            }
        }
    }
    for (def mid in ["a b c d e", "a  b", " a b ", "x_y z", "1 2 3"]) {
        $texts[] = $mid;
    }
    $texts[] = strings.replicate("a_b c|d e: *x* `y` ", 3000);
    def bad as list of string init [];
    for (def s in $texts) {
        for (def term in [false, true]) {
            if (rwText($s, $term) != rtTextRef($s, $term) and len($bad) < 5) {
                $bad[] = $s;
            }
        }
    }
    testing.assertEqual($bad, []);
}

# --- validation fixes (M32.11 follow-up) ---

# twInline is a one-paragraph document's inline content as compact JSON.
func twInline(src as string) as string {
    return json.encode(json.get(doctree.toJson(twTree($src).children[0]), "/root/children"));
}

# Escapes around a standalone link read as docutils 0.23.1 reads them (each
# expectation is its pseudo-XML in this tree's form): an escaped space is a
# space while links are looked for, a URI cannot start on an escaped character
# nor have one in its scheme, an address cannot have an escaped `@`.
func testStandaloneLinkEscapesAsDocutils() {
    def xy as string init jLink("http://x.y", "http://x.y");
    def cases as map of string to list of string init {
        "a\\ http://x.y": [jText("a"), $xy],
        "\\http://x.y": [jText("http://x.y")],
        "a\\http://x.y": [jText("ahttp://x.y")],
        "x\\@y.z": [jText("x@y.z")],
        "http\\://x.y": [jText("http://x.y")],
        "\\x@y.z": [jLink("mailto:x@y.z", "x@y.z")],
        "a\\.b@c.d": [jLink("mailto:a.b@c.d", "a.b@c.d")],
        "http://x\\.y": [$xy],
        "http://x.y\\.": [$xy, jText(".")],
        "\\\\http://x.y": [jText('\\http://x.y')],
        "http://x.y\\ b": [$xy, jText("b")],
        "mailto\\:x@y.z": [jText("mailto:"), jLink("mailto:x@y.z", "x@y.z")]
    };
    for (def src in $cases) {
        testing.assertEqual(
            "{$src}: " + twInline($src + "\n"),
            "{$src}: [" + strings.join($cases[$src], ",") + "]");
    }
}

# jText, jLink and jNode are nodes as JSON, for the fixtures.
func jText(s as string) as string {
    return '{"kind":"text","text":"' + $s + '"}';
}

func jLink(url as string, s as string) as string {
    return '{"kind":"link","url":"' + $url + '","children":[' + jText($s) + ']}';
}

func jNode(kind as string, cls as string, kids as list of string) as string {
    def attrs as string init "";
    if ($cls != "") {
        $attrs = '"attrs":{"class":"' + $cls + '"},';
    }
    return '{"kind":"' + $kind + '",' + $attrs + '"children":[' + strings.join($kids, ",") + ']}';
}

# A loss in the inline content of a tight body (an item, a definition, a
# field, a classifier) names that content, so "drop" leaves it out.
func testWriteDropInTightBodies() {
    def bad as string init '{"kind":"codespan","text":" x"}';
    def run as list of string init [jText("a "), $bad];
    def term as string init jNode("def_term", "", [jText("t")]);
    def classified as string init jNode(
        "def_term",
        "",
        [
            jText("t"),
            jNode("span", "classifier-delimiter", [jText(":")]),
            jText(" "),
            jNode("span", "classifier", [$bad])
        ]);
    def desc as string init jNode("def_desc", "", [jText("d")]);
    def cases as map of string to string init {
        jNode("list", "", [jNode("item", "", $run)]): "- a \\\n",
        jNode("definition_list", "", [$term, jNode("def_desc", "", $run)]): "t\n   a \\\n",
        jNode("paragraph", "", [jText("p")]) + "," +
            jNode(
            "definition_list",
            "field-list",
            [jNode("def_term", "", [jText("f")]), jNode("def_desc", "", $run)]): "p\n\n:f: a \\\n",
        jNode("definition_list", "", [$classified, $desc]): "t\n   d\n"
    };
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    for (def body in $cases) {
        def t as doctree.Node init doctree.fromJson(
            json.decode('{"doctree":1,"root":{"kind":"document","children":[' + $body + ']}}'));
        testing.assertEqual(write($t, $drop), $cases[$body]);
    }
    # A docinfo field's text dropped takes its metadata with it.
    testing.assertEqual(write(twTree(":f: a *b* c\n\n" + "x\n"), $drop), ":f: a *b* c\n\nx\n");
    def info as doctree.Node init twTree(":f: x\n");
    $info.children[0].children[1].children = doctree.fromJson(json.decode(
        '{"doctree":1,"root":{"kind":"document","children":[' + jNode("paragraph", "", $run) +
            ']}}')).children[0].children;
    $info.meta.extra = {"f": "a x"};
    testing.assertEqual(write($info, $drop), ":f: a \\\n");
}

# Shapes the validation found refused write back: text holding what rst reads
# as a link (escaped), a URL or address in markup, an empty admonition, a
# line-block line ending in a space, math holding backticks.
func testWriteValidationShapes() {
    for (def src in [
        "Mail *x@y.z* now.\n",
        "See **http://x.y/z** here.\n",
        "a_http://x.y/z\n",
        "[#]_http://x.y/z\n",
        "<[*]_x@y.z>\n",
        "x\\@y.z and \\http://a.b and mailto\\:q\\@r.s\n",
        ".. note::\n\n   \\\n",
        ".. admonition:: T\n\n   \\\n",
        "| a\n| = \\\n",
        "| \\  b\n",
        ":math:`a^2```\\\n",
        "term\n   x\\@y.z\n"
    ]) {
        def t as doctree.Node init twTree($src);
        testing.assertEqual(twTree(write($t, twDefault())), $t);
    }
    def link as doctree.Node init twPara([twText("see https://x.dev or a@b.cd")]);
    testing.assertEqual(twTree(write($link, twDefault())), $link);
}

# A heading's id is the slug of its title as docutils names it, without a
# diagnostic's text, and it writes back.
func testHeadingIdWithoutDiagnostic() {
    def t as doctree.Node init twTree("``a\n===\n");
    testing.assertEqual($t.children[0].attrs["id"], "a");
    testing.assertEqual(twTree("P\n\n``a\n===\n").children[1].attrs["id"], "a");
    testing.assertEqual(twTree(write($t, twDefault())), $t);
}

# Repeated titles get their ids in linear time: the next suffix is kept per
# slug (8,000 took 27 s). Up to three attempts, as timing is noisy.
func testRepeatedTitlesLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init twParseMillis(strings.replicate("x\n\nTitle\n=====\n\n", 500));
        def big as int init twParseMillis(strings.replicate("x\n\nTitle\n=====\n\n", 4000));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "500 in {$small} ms, 4000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    def ids as list of string init [];
    for (def h in twTree("A\n=\n\nA\n=\n\nA 2\n===\n\nA\n=\n").children) {
        $ids[] = $h.attrs["id"];
    }
    testing.assertEqual($ids, ["a", "a-2", "a-2-2", "a-3"]);
}

func twParseMillis(src as string) as int {
    def t0 as time.Time init time.now();
    parse($src);
    return time.milliseconds(time.sub(time.now(), $t0));
}

# Heading levels and metadata rst cannot write are named losses; "drop" gives
# a heading the level rst can write and leaves the metadata out.
func testWriteLevelsAndMetaLosses() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def cases as map of string to list of string init {
        "# A\n\n### B\n": [
            "/root/children/1/level: rst reads a section title at most one level below " +
                "the one before",
            "A\n====\n\nB\n====\n"
        ],
        "## A\n\n# B\n": [
            "/root/children/0/level: rst reads the first section title as level 1",
            "A\n====\n\nB\n====\n"
        ],
        "p\n\n### B\n": [
            "/root/children/1/level: rst reads the first section title as level 1",
            "p\n\nB\n====\n"
        ],
        "# A\n\n## B\n": [
            "/root/children/1/level: rst reads a lone level-2 title after a lone title " +
                "as the subtitle",
            "A\n====\n\nB\n====\n"
        ]
    };
    for (def src in $cases) {
        def t as doctree.Node init markdown.parse($src);
        testing.assertEqual(
            twRefusal($t),
            "rst.write: " + $cases[$src][0] + " (onLoss \"refuse\")");
        testing.assertEqual(write($t, $drop), $cases[$src][1]);
    }
    def titled as doctree.Node init twPara([twText("text")]);
    $titled.meta.title = "M";
    $titled.meta.extra = {"a/b": "1"};
    testing.assertEqual(
        twRefusal($titled),
        "rst.write: /root/meta/title: rst writes a document's title as its lone level-1 " +
            "title, opening it (onLoss \"refuse\")");
    testing.assertEqual(write($titled, $drop), "text\n");
    def lone as doctree.Node init twNode("heading", [twText("H")]);
    $lone.level = 3;
    testing.assertEqual(write($lone, $drop), "H\n====\n");
}

# --- references, targets and ids across a document -------------------

# hrefs is every link target of the HTML, in order.
func hrefs(src as string) as list of string {
    def out as list of string init [];
    for (def m in regex.findAll('href="([^"]*)"', h($src))) {
        $out[] = $m.groups[0];
    }
    return $out;
}

# References on one source line but in different cells or terms keep their own
# targets.
func testReferencesOnOneLineKeepTheirTargets() {
    def notes as string init "\n\n.. [1] one\n.. [2] two\n";
    def want as list of string init [
        "#footnote-1",
        "#footnote-2",
        "#footnote-reference-1",
        "#footnote-reference-2"
    ];
    for (def table in [
        "=====  =====\nA      B\n=====  =====\n[1]_   [2]_\n=====  =====",
        "+------+------+\n| [1]_ | [2]_ |\n+------+------+",
        ".. csv-table::\n\n   a [1]_\n   b [2]_"
    ]) {
        testing.assertEqual(hrefs($table + $notes), $want);
    }
    testing.assertEqual(
        hrefs("a__ : b__\n   def\n\n__ http://one\n__ http://two\n"),
        ["http://one", "http://two"]);
}

# Names that make one slug get ids of their own; a section keeps its id.
func testIdsAreUnique() {
    testing.assertEqual(
        h(".. _2024-results:\n\nOne\n\n.. _2025-results:\n\n`2024-results`_ `2025-results`_\n"),
        "<p id=\"results\">One</p><p id=\"results-2\"><a href=\"#results\">2024-results</a> " +
            "<a href=\"#results-2\">2025-results</a></p>");
    testing.assertEqual(
        h("Foo\n===\n\nBar\n===\n\n.. _foo:\n\npara foo_\n"),
        "<h1 id=\"foo\">Foo</h1><h1 id=\"bar\">Bar</h1><p id=\"foo-2\">para " +
            "<a href=\"#foo-2\">foo</a></p>");
    testing.assertEqual(
        hrefs("[2020a]_ [2021a]_\n\n.. [2020a] one\n.. [2021a] two\n"),
        ["#citation-a", "#citation-a-2"]);
}

func testDuplicateInternalTargetsReported() {
    testing.assertEqual(
        diagsOf(".. _a:\n\nOne\n\n.. _a:\n\nTwo a_\n"),
        ['warning 5: Duplicate explicit target name: "a".']);
    testing.assertEqual(
        h(".. _a:\n\nOne\n\n.. _a:\n\nTwo a_\n"),
        "<p id=\"a\">One</p><p id=\"a-2\">Two <a href=\"#a\">a</a></p>");
    testing.assertEqual(
        diagsOf("_`a` and _`a`\n"),
        ['warning 1: Duplicate explicit target name: "a".']);
    testing.assertEqual(
        diagsOf("[#a]_\n\n.. [#a] one\n.. [#a] two\n"),
        ['warning 4: Duplicate footnote label: "#a".']);
}

# Targets on consecutive lines name one place.
func testChainedTargetsShareTheUri() {
    testing.assertEqual(
        h(".. _archive:\n.. _sig: http://e.org/x\n\narchive_ sig_\n"),
        "<p><a href=\"http://e.org/x\">archive</a> <a href=\"http://e.org/x\">sig</a></p>");
}

func testAnonymousSubstitutionReference() {
    testing.assertEqual(h("|x|__\n\n.. |x| replace:: X\n"), "<p>X</p>");
    testing.assertEqual(
        diagsOf("|x|__\n\n.. |x| replace:: X\n"),
        ["error 1: Anonymous hyperlink mismatch: 1 references but 0 targets."]);
    testing.assertEqual(hrefs("|x|__\n\n.. |x| replace:: X\n\n__ http://u/\n"), ["http://u/"]);
}

func testEmbeddedAliasDefinesItsName() {
    testing.assertEqual(
        hrefs("`Python docs <python_>`_ and `Python docs`_\n\n.. _python: http://p\n"),
        ["http://p", "http://p"]);
}

func testLoneAnonymousMarker() {
    testing.assertEqual(h("para\n\n__\n"), "<p>para</p><p>__</p>");
    testing.assertEqual(
        diagsOf("para\n\n__\n"),
        ["error 3: Anonymous hyperlink target without a URI."]);
    doctree.toJson(parse("para\n\n__\n"));
}

# --- body elements ---------------------------------------------------

# A line that opens another element is not the title of the line under it.
func testMarkupLineIsNotATitle() {
    testing.assertEqual(
        h(".. _target:\n=====\nTitle\n=====\n\ntext\n"),
        "<h1 id=\"title\" class=\"title\">Title</h1><p>text</p>");
    testing.assertEqual(h("- a\n-----\n"), "<ul><li>a</li></ul><hr>");
}

func testNoBreakSpaceIsNotIndent() {
    testing.assertEqual(h("\u00a0Hello\nmore\n"), "<p>\u00a0Hello more</p>");
}

func testClassBeforeATitle() {
    testing.assertEqual(
        h(".. class:: special\n\nTitle\n=====\n\nB\n=\n"),
        "<h1 id=\"title\" class=\"special\">Title</h1><h1 id=\"b\">B</h1>");
    def t as doctree.Node init twTree(".. class:: x\n\nTitle\n=====\n\ntext\n");
    testing.assertEqual($t.children[0].attrs["class"], "title x");
    testing.assertEqual(twTree(write($t, twDefault())), $t);
}

func testDiagnosticLines() {
    testing.assertEqual(
        diagsOf("| a\n  cont\n  cont\n| b *x\n"),
        ["warning 4: Inline emphasis start-string without end-string."]);
    testing.assertEqual(
        diagsOf(":Author: me\ntext\n"),
        ["warning 2: Field list ends without a blank line; unexpected unindent."]);
}

# A simple table ends at its second border below the top.
func testSimpleTableEndsAtItsBorder() {
    def src as string init "=== ===\na   b\n=== ===\nc   d\n=== ===\nafter\n\nSection\n-------\n" +
        "\n=== ===\ne   f\n=== ===\n";
    testing.assertEqual(
        h($src),
        "<table><thead><tr><th>a</th><th>b</th></tr></thead><tbody><tr><td>c</td><td>d</td>" +
            "</tr></tbody></table><p>after</p><h1 id=\"section\">Section</h1><table><tbody>" +
            "<tr><td>e</td><td>f</td></tr></tbody></table>");
    testing.assertEqual(diagsOf($src), ["warning 6: Blank line required after table."]);
}

# --- directives ------------------------------------------------------

# refusedWith checks that a directive is reported with `msg` and kept as a
# literal block.
func refusedWith(src as string, msg as string) {
    testing.assertEqual(diagsOf($src), ["error 1: " + $msg]);
    testing.assertContains(h($src), "<pre class=\"literal-block\">");
}

func testDirectiveContentRefused() {
    refusedWith(
        ".. image:: x.png\n   :width: 5px\n\n   Lost\n",
        'The "image" directive takes no content.');
    refusedWith(".. rubric:: Hi\n\n   Lost\n", 'The "rubric" directive takes no content.');
    refusedWith(
        ".. image:: x.png\n   :alt: a\n   :alt: b\n",
        'The "image" directive has a duplicate option "alt".');
}

func testDirectiveNumbersRefused() {
    for (def bad in ["abc", "9223372036854775807", "99999999999999999999"]) {
        refusedWith(
            ".. contents::\n   :depth: " + $bad + "\n",
            "The \"contents\" directive's :depth: must be a whole number of at most 9 digits; " +
                "\"" + $bad + "\" is invalid.");
        refusedWith(
            ".. list-table::\n   :header-rows: " + $bad + "\n\n   * - a\n",
            "The \"list-table\" directive's :header-rows: is not a row count of the table.");
        refusedWith(
            ".. list-table::\n   :stub-columns: " + $bad + "\n\n   * - a\n",
            "The \"list-table\" directive's :stub-columns: is not a column count of the table.");
    }
}

func testTableOptionsRefused() {
    refusedWith(
        ".. csv-table::\n   :escape: \\\n\n   a, b\n",
        "The \"csv-table\" directive's :escape: option is not supported; double a quote in a " +
            "quoted field.");
    testing.assertEqual(
        len(check(".. list-table::\n   :align: sideways\n\n   * - a\n     - b\n")),
        1);
}

func testDirectiveOptionLines() {
    testing.assertEqual(
        h(".. note:: text here\n   :class: x\n   :name: foo\n"),
        "<div id=\"foo\" class=\"admonition admonition-note x\"><p class=\"admonition-title\">" +
            "Note</p><p>text here</p></div>");
    testing.assertEqual(
        h(".. image:: x.png\n   :alt: a\n     long\n   :width: 5px\n"),
        "<p><img src=\"x.png\" alt=\"a long\" width=\"5px\"></p>");
}

# --- cost ------------------------------------------------------------

func limitOf(src as string) as string {
    try {
        parse($src);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# What a short text multiplies into is capped before it is built.
func testExpansionLimits() {
    # Contents lists of all the headings.
    def local as string init strings.replicate(".. contents::\n   :local:\n\n", 1000);
    testing.assertEqual(limitOf($local + strings.replicate("A\n=\n\n", 1000)), "limit");
    # Text of a substitution, and of a target's URL.
    def long as string init strings.replicate("b", 20000);
    testing.assertEqual(
        limitOf(".. |a| replace:: " + $long + "\n\n" + strings.replicate("|a| ", 1000) + "\n"),
        "limit");
    testing.assertEqual(
        limitOf(".. _a: http://x/" + $long + "\n\n" + strings.replicate("a_ ", 1000) + "\n"),
        "limit");
    # Lines times columns of a simple table.
    def border as string init strings.replicate("= ", 500) + "=\n";
    testing.assertEqual(limitOf($border + strings.replicate("a\n", 500) + $border), "limit");
}

# Parsing takes time in proportion to the text: 8 times the input may take 24
# times as long (quadratic: 64). Up to three attempts, as timing is noisy.
func testParseLinearTime() {
    def units as map of string to string init {
        "": "-_ ",
        "\\ ": "\u00e9http://a ",
        "x\n\n": "== ==\nx\n\n",
        "y\n\n": "  a\n\n  -- b\n\n",
        "z\n\n": "*a\n\n",
        "| a\n": " b\n"
    };
    def times as map of string to int init {
        "": 500,
        "\\ ": 150,
        "x\n\n": 150,
        "y\n\n": 300,
        "z\n\n": 200,
        "| a\n": 3000
    };
    for (def head in $units) {
        def tries as list of string init [];
        while (len($tries) < 3) {
            def n as int init $times[$head];
            def small as int init twParseMillis($head + strings.replicate($units[$head], $n));
            def big as int init twParseMillis($head + strings.replicate($units[$head], 8 * $n));
            if ($big < 24 * $small + 100) {
                break;
            }
            $tries[] = "{$small} ms, 8 times as much {$big} ms";
        }
        testing.assertEqual(
            "{$units[$head]}{len($tries) < 3} {$tries}",
            "{$units[$head]}true {$tries}");
    }
}

# --- write -----------------------------------------------------------

# Markup in inline markup is written as its text under "drop", and named as a
# loss.
func testWriteDropKeepsNestedText() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def cases as map of string to string init {
        "[a `b` c](http://x/)": "`a b c <http://x/>`__\n",
        "x **a `b` c** y": "x **a b c** y\n",
        "x *a **b** c* y": "x *a b c* y\n"
    };
    for (def src in $cases) {
        def t as doctree.Node init markdown.parse($src);
        testing.assertEqual(write($t, $drop), $cases[$src]);
        testing.assertEqual(len(doctree.losses($t, WRITE_CAPS)), 1);
    }
    def spaced as doctree.Node init twPara([
        twText("some"),
        twNode("strong", [twText(" bold ")]),
        twText("end")
    ]);
    testing.assertEqual(write($spaced, $drop), "some **bold** end\n");
    testing.assertEqual(write(twTree("see _`here` now\n"), $drop), "see _`here` now\n");
    testing.assertEqual(write(twTree("term : \\\n   def\n"), $drop), "term\n   def\n");
}

# Losses of one pass are taken out together.
func testWriteDropManyLosses() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def bad as doctree.Node init twNode("codespan", []);
    $bad.text = " x";
    def kids as list of doctree.Node init [];
    for (def k in 0..400) {
        $kids[] = $bad;
        $kids[] = twText("w{$k} ");
    }
    def t0 as time.Time init time.now();
    def out as string init write(twPara($kids), $drop);
    testing.assertTrue(strings.startsWith($out, "w0 w1 w2 "));
    testing.assertTrue(strings.contains($out, " w399"));
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(5000));
}

# What the reader makes of a title does not come back after it was dropped.
func testWriteDropEnds() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def t as doctree.Node init parse("A\n=\n\nx\n\nB\n-\n");
    $t.children[1] = twNode("page_break", []);
    testing.assertEqual(write($t, $drop), "A\n====\n\nB\n====\n");
}

func testWriteNumbersChecked() {
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    def l as doctree.Node init twNode("list", [twNode("item", [twText("hey")])]);
    $l.ordered = true;
    for (def start in ["abc", "-1", "99999999999999999999"]) {
        $l.attrs = {"start": $start};
        testing.assertEqual(
            twRefusal($l),
            "rst.write: /root/attrs/start: a list starts at a whole number of up to 9 digits " +
                "(onLoss \"refuse\")");
        testing.assertEqual(write($l, $drop), "1. hey\n");
    }
    def t as doctree.Node init twNode(
        "table",
        [twNode("row", [twNode("cell", [twText("a")]), twNode("cell", [twText("b")])])]);
    $t.attrs = {"headerRows": "99999999999999999999"};
    testing.assertEqual(
        twRefusal($t),
        "rst.write: /root/attrs/headerRows: a table's header rows are a whole number " +
            "(onLoss \"refuse\")");
}

func testWriteNestedLineBlock() {
    def t as doctree.Node init twTree("| one\n|   nested\n|\n| two\n");
    testing.assertEqual(twTree(write($t, twDefault())), $t);
}

# The first line of a wrapped paragraph never becomes an adornment.
func testWriteWrapGuardsAdornments() {
    def o as WriteOptions init twDefault();
    $o.width = 3;
    testing.assertEqual(write(parse("\\\\ a b\n"), $o), "\\\\ a\nb\n");
}

# Footnotes are numbered in linear time, and the characters of symbol labels
# are counted.
func symbolNotes(n as int) as int {
    def refs as Refs;
    for (def k in 0..$n) {
        $refs.footDefs[] = FootDef{key: "k{$k}", kind: "symbol", name: "*", line: 1};
    }
    return len(finishRefs($refs).noteLabelByKey);
}

func testFootnoteNumbering() {
    def t0 as time.Time init time.now();
    testing.assertEqual(symbolNotes(3000), 3000);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(5000));
    testing.assertThrowsArgs("symbolNotes", [14000], "limit");
}

# A footnote label reST cannot give becomes the next free number under "drop".
func testWriteRenumbersFootnotes() {
    def t as doctree.Node init twTree("a [3]_ b [*]_\n\n.. [3] x\n.. [*] y\n");
    $t.children[1].attrs["label"] = "n";
    $t.children[0].children[1].text = "n";
    testing.assertTrue(strings.contains(twRefusal($t), "a number of its own"));
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    testing.assertEqual(write($t, $drop), "a [1]_ b [2]_\n\n.. [1] x\n\n.. [2] y\n");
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
