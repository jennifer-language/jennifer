# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# markdown_test.j - white-box tests for markdown.j. Run with:
#
#     jennifer test modules/markdown_test.j
#
# The overlay splices markdown.j in front of this file, so the tests reach its
# private helpers (parseInline, parseBlocks, lineType) and private structs
# (Span, Block) by bare identifier, alongside its exported toHtml / toAnsi. The
# spliced `import ... as ansi;` also makes `ansi.strip` reachable, so toAnsi
# output is compared with styling removed (deterministic regardless of TTY).
use testing;
use binary;
use encoding;
use fs;
use hash;
use os;
use compress;
use regex;
use time;
use meta;
import "./ansi.j" as ansi;
import "./pdf.j" as pdf;

# --- inline scanner (white-box) ---

func inlineOf(s as string) {
    def no as map of string to list of string init {};
    return parseInline($s, $no, 1, false, MAX_DOC_NODES).nodes;
}

def const MDIMGPNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAIAAABxZ0isAAAAGklEQVR42mNkYG" +
    "BQYBDBRCwMGiIMDFgQPSQAwgMFakXvt1IAAAAASUVORK5CYII=";

func testInlinePlain() {
    def ns as list of doctree.Node init inlineOf("just words");
    testing.assertEqual(len($ns), 1);
    testing.assertEqual($ns[0].kind, "text");
    testing.assertEqual($ns[0].text, "just words");
}
func testInlineMixed() {
    def ns as list of doctree.Node init inlineOf("a **b** c `d` [e](u)");
    testing.assertEqual(len($ns), 6);
    testing.assertEqual($ns[0].kind, "text");
    testing.assertEqual($ns[1].kind, "strong");
    testing.assertEqual(doctree.text($ns[1]), "b");
    testing.assertEqual($ns[3].kind, "codespan");
    testing.assertEqual($ns[3].text, "d");
    testing.assertEqual($ns[5].kind, "link");
    testing.assertEqual(doctree.text($ns[5]), "e");
    testing.assertEqual($ns[5].url, "u");
}
func testInlineEmphasis() {
    def ns as list of doctree.Node init inlineOf("*it*");
    testing.assertEqual($ns[0].kind, "emphasis");
    testing.assertEqual(doctree.text($ns[0]), "it");
}
# Space-flanked `*` (multiplication / decoration) is not emphasis (CommonMark
# flanking rules).
func testInlineSpaceFlankedStarIsLiteral() {
    def ns as list of doctree.Node init inlineOf("compute 3 * 4 * 5 fast");
    testing.assertEqual(len($ns), 1);
    testing.assertEqual($ns[0].kind, "text");
    testing.assertEqual($ns[0].text, "compute 3 * 4 * 5 fast");
    # But a tight `*x*` still emphasizes.
    def em as list of doctree.Node init inlineOf("a *x* b");
    testing.assertEqual($em[1].kind, "emphasis");
    testing.assertEqual(doctree.text($em[1]), "x");
}
func testInlineUnterminatedIsText() {
    # A lone marker with no closer stays literal text.
    def ns as list of doctree.Node init inlineOf("a * b ` c");
    testing.assertEqual(len($ns), 1);
    testing.assertEqual($ns[0].kind, "text");
    testing.assertEqual($ns[0].text, "a * b ` c");
}

# --- block parser (white-box) ---
func testLineClassifiers() {
    testing.assertTrue(isThematicBreak("- - -"));
    testing.assertFalse(isThematicBreak("--"));
    testing.assertEqual(scanAtx("## H ##").text, "H");
    testing.assertFalse(scanAtx("#5 bolt").ok);
    testing.assertEqual(fenceOpen("```py"), "```");
    testing.assertEqual(fenceOpen("~~~~"), "~~~~");
    testing.assertEqual(fenceOpen("``` a`b"), "");
    testing.assertTrue(listMarker("1) x", 0).ordered);
    testing.assertEqual(listMarker("- x", 0).offset, 2);
    testing.assertFalse(listMarker("-x", 0).ok);
    testing.assertEqual(htmlStart("<div>"), 6);
    testing.assertEqual(htmlStart("<!-- c -->"), 2);
    testing.assertEqual(htmlStart("<span>"), 7);
    testing.assertEqual(htmlStart("<https://x>"), 0);
}
func testParseBlocksMixed() {
    def ks as list of doctree.Node init doctree.children(parse("# Title\n\npara text\n\n- a\n- b"));
    testing.assertEqual(len($ks), 3);
    testing.assertEqual($ks[0].kind, "heading");
    testing.assertEqual($ks[0].level, 1);
    testing.assertEqual($ks[1].kind, "paragraph");
    testing.assertEqual($ks[2].kind, "list");
    testing.assertFalse($ks[2].ordered);
    testing.assertEqual(len($ks[2].children), 2);
}
func testParagraphJoinsLines() {
    def ks as list of doctree.Node init doctree.children(parse("one\ntwo\nthree"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual(doctree.text($ks[0]), "one two three");
}
func testOrderedThenUnorderedSplit() {
    # Switching list type ends one list and starts another.
    def ks as list of doctree.Node init doctree.children(parse("1. a\n2. b\n- c"));
    testing.assertEqual(len($ks), 2);
    testing.assertTrue($ks[0].ordered);
    testing.assertFalse($ks[1].ordered);
}
func testFenceContent() {
    def ks as list of doctree.Node init doctree.children(parse("```\nl1\nl2\n```"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "code");
    testing.assertEqual($ks[0].text, "l1\nl2");
}
# A longer opening fence is not closed by a shorter inner backtick run: a
# ````-fenced block may contain a ``` line.
func testFenceLongerFenceContainsShorter() {
    def ks as list of doctree.Node init doctree.children(parse("````\ncode with ``` inside\n````"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "code");
    testing.assertEqual($ks[0].text, "code with ``` inside");
}

# --- images, blockquotes, nested lists ---
func testInlineImage() {
    def ns as list of doctree.Node init inlineOf("![a cat](/cat.png)");
    testing.assertEqual(len($ns), 1);
    testing.assertEqual($ns[0].kind, "image");
    testing.assertEqual($ns[0].text, "a cat");
    testing.assertEqual($ns[0].url, "/cat.png");
    # an image mixed with surrounding text and a title
    def mixed as list of doctree.Node init inlineOf("see ![x](/u.png \"t\") end");
    testing.assertEqual($mixed[1].kind, "image");
    testing.assertEqual($mixed[1].title, "t");
}
func testHtmlImage() {
    testing.assertEqual(
        toHtml("![a cat](/cat.png \"kitty\")"),
        "<p><img src=\"/cat.png\" alt=\"a cat\" title=\"kitty\"></p>");
}
# XHTML output (for an EPUB / XHTML content document): void elements self-close.
# HTML5 output is unchanged; both escape identically.
func testXhtmlVoidSelfCloses() {
    testing.assertEqual(toHtml("---\n"), "<hr>");
    testing.assertEqual(toXhtml("---\n"), "<hr />");
    testing.assertEqual(
        toXhtml("![a cat](/cat.png)"),
        "<p><img src=\"/cat.png\" alt=\"a cat\" /></p>");
    # doctree.render("xhtml", doc) is the same path as toXhtml.
    testing.assertEqual(doctree.render("xhtml", parse("---\n")), "<hr />");
    # A non-void element is identical in both modes.
    testing.assertEqual(toXhtml("a **b**"), toHtml("a **b**"));
}
# An image src runs through the same scheme allowlist as a link href.
func testHtmlImageNeutralizesScriptSrc() {
    def out as string init toHtml("![x](javascript:alert(1))");
    testing.assertContains($out, "src=\"#\"");
    testing.assertFalse(strings.contains($out, "src=\"javascript"));
}
func testBlockquoteParse() {
    def ks as list of doctree.Node init doctree.children(parse("> hello\n> world"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "quote");
    testing.assertEqual(len($ks[0].children), 1);
    testing.assertEqual($ks[0].children[0].kind, "paragraph");
}
func testHtmlBlockquote() {
    testing.assertEqual(
        toHtml("> quoted **text**"),
        "<blockquote><p>quoted <strong>text</strong></p></blockquote>");
}
# A `> >` line nests one blockquote inside another (parsed recursively).
func testHtmlNestedBlockquote() {
    testing.assertEqual(
        toHtml("> a\n>\n> > b"),
        "<blockquote><p>a</p><blockquote><p>b</p></blockquote></blockquote>");
}
# A blockquote can hold a list.
func testHtmlBlockquoteWithList() {
    testing.assertEqual(
        toHtml("> - a\n> - b"),
        "<blockquote><ul><li>a</li><li>b</li></ul></blockquote>");
}
func testNestedListParse() {
    def ks as list of doctree.Node init doctree.children(parse("- a\n  - b\n  - c\n- d"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "list");
    def items as list of doctree.Node init $ks[0].children;
    testing.assertEqual(len($items), 2); # a, d at the top level
    testing.assertEqual($items[0].children[0].text, "a");
    testing.assertEqual(len($items[0].children[1].children), 2); # b, c nested under a
    testing.assertEqual(len($items[1].children), 1); # d has no nesting
}
func testHtmlNestedList() {
    testing.assertEqual(
        toHtml("- a\n  - b\n  - c\n- d"),
        "<ul><li>a<ul><li>b</li><li>c</li></ul></li><li>d</li></ul>");
}
func testHtmlNestedOrderedUnderUnordered() {
    testing.assertEqual(
        toHtml("- top\n  1. one\n  2. two"),
        "<ul><li>top<ol><li>one</li><li>two</li></ol></li></ul>");
}
func testAnsiNestedList() {
    testing.assertEqual(ansi.strip(toAnsi("- a\n  - b\n- c")), "  - a\n    - b\n  - c");
}
# Inconsistently indented deeper items (4 then 2 spaces, both under `a`) must not
# drop content: the second deeper run merges into the first item's sub-list.
func testNestedListInconsistentIndentKeepsAll() {
    testing.assertEqual(
        toHtml("- a\n    - b\n  - c"),
        "<ul><li>a<ul><li>b</li><li>c</li></ul></li></ul>");
}
# A three-level list nests to three depths.
func testNestedListThreeLevels() {
    testing.assertEqual(
        toHtml("- a\n  - b\n    - c\n- d"),
        "<ul><li>a<ul><li>b<ul><li>c</li></ul></li></ul></li><li>d</li></ul>");
}
func testAnsiBlockquote() {
    testing.assertEqual(ansi.strip(toAnsi("> hello\n> world")), "> hello world");
}

# --- HTML rendering (public) ---
func testHtmlHeading() {
    testing.assertEqual(toHtml("## Hi & <you>"), "<h2>Hi &amp; &lt;you&gt;</h2>");
}
func testHtmlEmphasisAndCode() {
    testing.assertEqual(
        toHtml("a **b** *c* `d<e>`"),
        "<p>a <strong>b</strong> <em>c</em> <code>d&lt;e&gt;</code></p>");
}
func testHtmlLinkEscapesHref() {
    testing.assertEqual(
        toHtml("[t](http://x/?a=1&b=2)"),
        "<p><a href=\"http://x/?a=1&amp;b=2\">t</a></p>");
}
func testHtmlNestedInlineInStrong() {
    # a link inside bold survives (was flattened, dropping the link)
    testing.assertEqual(
        toHtml("x **[label](guide.md)** y"),
        "<p>x <strong><a href=\"guide.md\">label</a></strong> y</p>");
    # code inside bold
    testing.assertEqual(toHtml("**`code`**"), "<p><strong><code>code</code></strong></p>");
    # emphasis inside bold
    testing.assertEqual(
        toHtml("**outer *inner* rest**"),
        "<p><strong>outer <em>inner</em> rest</strong></p>");
}
func testHtmlNestedInlineInLink() {
    # bold inside a link label survives
    testing.assertEqual(
        toHtml("[**bold** link](u)"),
        "<p><a href=\"u\"><strong>bold</strong> link</a></p>");
}
func testHtmlLinkLabelWithCodeBrackets() {
    # a `]` inside a code span in the label does not end the label
    testing.assertEqual(
        toHtml("see [the `$xs[]` sugar](guide.md) ok"),
        "<p>see <a href=\"guide.md\">the <code>$xs[]</code> sugar</a> ok</p>");
}
func testHtmlLinkLabelWithNestedBrackets() {
    # a balanced nested bracket pair is part of the label
    testing.assertEqual(toHtml("[a [b] c](u)"), "<p><a href=\"u\">a [b] c</a></p>");
    testing.assertEqual(toHtml("[argv[0]](u)"), "<p><a href=\"u\">argv[0]</a></p>");
}
# Bracket matching around code spans: a code span (closed or not) before or
# between links / images, and a `]` inside a code span between two links.
func testHtmlBracketsAroundCodeSpans() {
    testing.assertEqual(
        toHtml('`x` ![a](b.png) and [c](d)'),
        '<p><code>x</code> <img src="b.png" alt="a"> and <a href="d">c</a></p>');
    testing.assertEqual(toHtml('` [a](b) tail'), '<p>` <a href="b">a</a> tail</p>');
    testing.assertEqual(
        toHtml('one [a](u1) `]` two [b](u2)'),
        '<p>one <a href="u1">a</a> <code>]</code> two <a href="u2">b</a></p>');
    # CommonMark: an image's alt is its description's plain text.
    testing.assertEqual(toHtml('![x [y](z)](w) end'), '<p><img src="w" alt="x y"> end</p>');
    testing.assertEqual(
        toHtml('`a` `b` [c](d) ``'),
        # An unmatched backtick run is literal (CommonMark).
        '<p><code>a</code> <code>b</code> <a href="d">c</a> ``</p>');
}
func testScanDestCountsDepth() {
    # the destination ends at the `)` that balances, not the first one seen
    def cs as list of string init strings.chars("a(b)c)d");
    testing.assertEqual(scanDest($cs, 0, false).end, 5);
    # and a destination that never balances is not one
    def open as list of string init strings.chars("a(b");
    testing.assertFalse(scanDest($open, 0, false).ok);
}
func testHtmlLinkDestWithBalancedParens() {
    # a DOI carries a parenthesised year, so the first `)` is not the end of the
    # destination - reading it as the end truncated the href and spilled the
    # remainder of the URL into the paragraph as text
    testing.assertEqual(
        toHtml("[NW](https://doi.org/10.1016/0022-2836(70)90057-4)"),
        "<p><a href=\"https://doi.org/10.1016/0022-2836(70)90057-4\">NW</a></p>");
    # nested pairs
    testing.assertEqual(
        toHtml("[x](https://e.com/a(b(c)d)e)"),
        "<p><a href=\"https://e.com/a(b(c)d)e\">x</a></p>");
    # two such links on one line still end where they should
    testing.assertEqual(
        toHtml("[a](https://e.com/q?x=(1)) and [b](https://e.com/z(2))"),
        "<p><a href=\"https://e.com/q?x=(1)\">a</a> and " +
            "<a href=\"https://e.com/z(2)\">b</a></p>");
}
func testHtmlLinkDestWithEscapedParen() {
    # an escaped parenthesis is data rather than structure, and the backslash
    # does not survive into the href
    testing.assertEqual(
        toHtml("[x](https://e.com/a\\)b) end"),
        "<p><a href=\"https://e.com/a)b\">x</a> end</p>");
}
func testHtmlLinkDestUnbalancedIsNotALink() {
    # parentheses that never balance close no link, and the text stays literal
    testing.assertEqual(toHtml("[x](a(b"), "<p>[x](a(b</p>");
    # a stray `)` after a complete link is text, as before
    testing.assertEqual(toHtml("[a](u)x)"), "<p><a href=\"u\">a</a>x)</p>");
}
func testHtmlImageDestWithBalancedParens() {
    testing.assertEqual(
        toHtml("![alt](https://e.com/i(1).png)"),
        "<p><img src=\"https://e.com/i(1).png\" alt=\"alt\"></p>");
}
func testHtmlLinkTitleAfterParenthesisedUrl() {
    # the title still splits off the destination when the URL holds parentheses
    testing.assertEqual(
        toHtml("[a](https://e.com/x(y) \"T\")"),
        "<p><a href=\"https://e.com/x(y)\" title=\"T\">a</a></p>");
}
func testHtmlLists() {
    testing.assertEqual(toHtml("- a\n- b"), "<ul><li>a</li><li>b</li></ul>");
    testing.assertEqual(toHtml("1. a\n2. b"), "<ol><li>a</li><li>b</li></ol>");
}
func testListLazyContinuation() {
    # a soft-wrapped item stays one item in one list (was split into two lists)
    def md as string init "- **a** first item\n  continued on the next line\n- **b** second item\n";
    testing.assertEqual(
        toHtml($md),
        "<ul><li><strong>a</strong> first item continued on the next line</li><li><strong>" +
            "b</strong> second item</li></ul>");
}
func testListContinuationOrdered() {
    def md as string init "1. one line\n   wraps here\n2. two\n";
    testing.assertEqual(toHtml($md), "<ol><li>one line wraps here</li><li>two</li></ol>");
}
func testListBlankEndsItemThenParagraph() {
    # a blank line still ends the list; the following text is its own paragraph
    def md as string init "- item\n\nplain paragraph\n";
    testing.assertEqual(toHtml($md), "<ul><li>item</li></ul><p>plain paragraph</p>");
}
func testHtmlThematicBreak() {
    testing.assertEqual(toHtml("a\n\n---\n\nb"), "<p>a</p><hr><p>b</p>");
    # a spaced dash run is a rule, not a list
    testing.assertEqual(toHtml("- - -"), "<hr>");
    testing.assertEqual(toHtml("***"), "<hr>");
    testing.assertEqual(toHtml("___"), "<hr>");
}
func testHtmlRawBlock() {
    # SECURITY: raw HTML blocks are ESCAPED by default, so untrusted Markdown
    # (a README, a comment) cannot inject a <script> or an event handler.
    testing.assertEqual(
        toHtml("<div class=\"x\">\nraw\n</div>"),
        "&lt;div class=\"x\"&gt;\nraw\n&lt;/div&gt;");
    testing.assertEqual(toHtml("<!-- note -->"), "&lt;!-- note --&gt;");
    testing.assertEqual(
        toHtml("<script>alert(1)</script>"),
        "&lt;script&gt;alert(1)&lt;/script&gt;");
    testing.assertEqual(
        toHtml("<img src=x onerror=alert(1)>"),
        "&lt;img src=x onerror=alert(1)&gt;");
}
func testHtmlRawBlockOptIn() {
    # A trusted caller opts back in to verbatim passthrough.
    testing.assertEqual(
        toHtml("<div class=\"x\">\nraw\n</div>", HtmlOptions{allowRawHtml: true}),
        "<div class=\"x\">\nraw\n</div>");
    testing.assertEqual(
        toHtml("<script>ok()</script>", HtmlOptions{allowRawHtml: true}),
        "<script>ok()</script>");
    # allowRawHtml false is identical to the default toHtml (escaped).
    testing.assertEqual(toHtml("<b>x</b>", HtmlOptions{allowRawHtml: false}), toHtml("<b>x</b>"));
}
func testHtmlIndentedCode() {
    testing.assertEqual(
        toHtml("para\n\n    indented code\n\nafter"),
        "<p>para</p><pre><code>indented code</code></pre><p>after</p>");
}
func testHtmlAutolinkUri() {
    testing.assertEqual(
        toHtml("see <https://example.com/x> ok"),
        "<p>see <a href=\"https://example.com/x\">https://example.com/x</a> ok</p>");
}
func testHtmlAutolinkEmail() {
    testing.assertEqual(
        toHtml("mail <a@b.com> me"),
        "<p>mail <a href=\"mailto:a@b.com\">a@b.com</a> me</p>");
}
func testHtmlAutolinkNotHtmlBlock() {
    # a bare autolink line is prose, not a raw HTML block
    testing.assertEqual(
        toHtml("<https://example.com>"),
        "<p><a href=\"https://example.com\">https://example.com</a></p>");
}
func testHtmlAngleBracketsStayLiteral() {
    # angle text that is neither an autolink nor a tag stays escaped
    testing.assertEqual(toHtml("compare <x and >y"), "<p>compare &lt;x and &gt;y</p>");
}
func testAnsiThematicBreakAndHtmlDropped() {
    # a rule renders as a dashed line; a raw HTML block is dropped
    testing.assertTrue(strings.contains(toAnsi("a\n\n---\n\nb"), "----"));
    testing.assertTrue(not strings.contains(toAnsi("<div>\nx\n</div>"), "div"));
}
func testHtmlCodeBlockEscapes() {
    testing.assertEqual(toHtml("```\nx < y & z\n```"), "<pre><code>x &lt; y &amp; z</code></pre>");
}

# --- ANSI rendering (public, styling stripped for determinism) ---
func testAnsiHeadingPlain() {
    testing.assertEqual(ansi.strip(toAnsi("# Title")), "Title");
}
func testAnsiListMarkers() {
    testing.assertEqual(ansi.strip(toAnsi("- one\n- two")), "  - one\n  - two");
}
func testAnsiOrderedNumbers() {
    testing.assertEqual(ansi.strip(toAnsi("1. a\n2. b")), "  1. a\n  2. b");
}
func testAnsiLinkShowsUrl() {
    testing.assertEqual(ansi.strip(toAnsi("see [site](http://x)")), "see site (http://x)");
}
func testAnsiCodeBlockIndented() {
    testing.assertEqual(ansi.strip(toAnsi("```\nl1\nl2\n```")), "    l1\n    l2");
}
func testAnsiBlocksSeparated() {
    # Two blocks are separated by a blank line.
    testing.assertEqual(ansi.strip(toAnsi("# H\n\nbody")), "H\n\nbody");
}

# --- authoring helpers (public) ---
func testAuthorHeader() {
    testing.assertEqual(header("h1", "Top"), "# Top");
    testing.assertEqual(header("h3", "Sub"), "### Sub");
    testing.assertEqual(header("h6", "Deep"), "###### Deep");
}
func testAuthorHeaderBadLevelThrows() {
    testing.assertThrows("badHeader", "value");
}
func badHeader() {
    return header("h7", "x");
}
func testAuthorStyle() {
    testing.assertEqual(style("bold", "b"), "**b**");
    testing.assertEqual(style("italic", "i"), "*i*");
    testing.assertEqual(style("code", "c"), "`c`");
}
func testAuthorStyleBadKindThrows() {
    testing.assertThrows("badStyle", "value");
}
func badStyle() {
    return style("underline", "x");
}
func testAuthorLink() {
    testing.assertEqual(link("site", "http://x"), "[site](<http://x>)");
}
func testAuthorLists() {
    def items as list of string init ["a", "b", "c"];
    testing.assertEqual(bullets($items), "- a\n- b\n- c");
    testing.assertEqual(numbered($items), "1. a\n2. b\n3. c");
}
func testAuthorCodeBlock() {
    testing.assertEqual(codeBlock("x = 1"), "```\nx = 1\n```");
}
# Authoring output round-trips back through the renderer.
func testAuthorRoundTripsToHtml() {
    def doc as string init header("h2", "T") + "\n\n" + style("bold", "hi") + " " + link("z", "u");
    testing.assertEqual(toHtml($doc), "<h2>T</h2><p><strong>hi</strong> <a href=\"u\">z</a></p>");
}
func testTableBasic() {
    def rows as list of list of string init [];
    $rows[] = ["Ada", "95"];
    $rows[] = ["Bo", "88"];
    def out as string init table(["Name", "Score"], [], $rows);
    testing.assertEqual($out, "| Name | Score |\n| --- | --- |\n| Ada | 95 |\n| Bo | 88 |");
}
func testTableAlignment() {
    def out as string init table(["L", "C", "R"], ["left", "center", "right"], []);
    testing.assertEqual($out, "| L | C | R |\n| :--- | :---: | ---: |");
}
func testTableEscapesPipeAndNewline() {
    def rows as list of list of string init [];
    $rows[] = ["a|b", "c\nd"];
    def out as string init table(["X", "Y"], [], $rows);
    testing.assertEqual($out, "| X | Y |\n| --- | --- |\n| a\\|b | c d |");
}
func testTableShortRowPads() {
    def rows as list of list of string init [];
    $rows[] = ["only"];
    def out as string init table(["A", "B", "C"], [], $rows);
    testing.assertEqual($out, "| A | B | C |\n| --- | --- | --- |\n| only |  |  |");
}
func testTableBadAlignThrows() {
    testing.assertThrows("badTable", "value");
}
func badTable() {
    return table(["A"], ["middle"], []);
}
# White-box: private alignment-cell mapping.
func testPrivateAlignSep() {
    testing.assertEqual(alignSep("left"), ":---");
    testing.assertEqual(alignSep("right"), "---:");
    testing.assertEqual(alignSep("center"), ":---:");
    testing.assertEqual(alignSep(""), "---");
    testing.assertEqual(alignSep("none"), "---");
}

# --- table parsing (white-box + public) ---
func testSplitCells() {
    def c as list of string init splitCells("| a | b\\|c | d |");
    testing.assertEqual(len($c), 3);
    testing.assertEqual($c[0], "a");
    testing.assertEqual($c[1], "b|c"); # escaped pipe is literal
    testing.assertEqual($c[2], "d");
}
func testDelimiterRowDetection() {
    testing.assertTrue(isDelimiterRow("| --- | :---: |"));
    testing.assertTrue(isDelimiterRow("---"));
    testing.assertFalse(isDelimiterRow("| a | b |"));
    testing.assertFalse(isDelimiterRow(""));
}
func testParseAligns() {
    def a as list of string init parseAligns("| :--- | ---: | :---: | --- |");
    testing.assertEqual($a[0], "left");
    testing.assertEqual($a[1], "right");
    testing.assertEqual($a[2], "center");
    testing.assertEqual($a[3], "none");
}
func testParseBlocksTable() {
    def ks as list of doctree.Node init doctree.children(parse("| A | B |\n| --- | ---: |\n" +
        "| 1 | 2 |\n| 3 | 4 |"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "table");
    testing.assertEqual(len($ks[0].children[0].children), 2);
    testing.assertEqual($ks[0].children[0].children[1].align, "right");
    testing.assertEqual(len($ks[0].children), 3);
    testing.assertEqual(doctree.text($ks[0].children[1].children[1]), "2");
}
func testTableInterruptsParagraph() {
    def ks as list of doctree.Node init doctree.children(parse("intro\n| a | b |\n" +
        "| --- | --- |\n| 1 | 2 |"));
    testing.assertEqual(len($ks), 2);
    testing.assertEqual($ks[0].kind, "paragraph");
    testing.assertEqual($ks[1].kind, "table");
}
# A pipe line with no delimiter row underneath is an ordinary paragraph.
func testPipeLineWithoutDelimiterIsParagraph() {
    def ks as list of doctree.Node init doctree.children(parse("a | b | c"));
    testing.assertEqual(len($ks), 1);
    testing.assertEqual($ks[0].kind, "paragraph");
}
func testHtmlTable() {
    def src as string init "| N | S |\n| :--- | ---: |\n| Ada | 95 |";
    testing.assertEqual(
        toHtml($src),
        "<table><thead><tr><th align=\"left\">N</th><th align=\"right\">S</th></tr></thead>" +
            "<tbody><tr><td align=\"left\">Ada</td><td align=\"right\">95</td></tr>" +
            "</tbody></table>");
}
# EPUB 3 refuses `align` on a cell (RSC-005): XHTML writes it as a style.
func testXhtmlTableAlignIsAStyle() {
    def src as string init "| N | S | C |\n| :--- | ---: | --- |\n| Ada | 95 | x |";
    testing.assertEqual(
        toXhtml($src),
        '<table><thead><tr><th style="text-align: left;">N</th>' +
            '<th style="text-align: right;">S</th><th>C</th></tr></thead>' +
            '<tbody><tr><td style="text-align: left;">Ada</td>' +
            '<td style="text-align: right;">95</td><td>x</td></tr></tbody></table>');
    # nested inside a list item too
    testing.assertContains(
        toXhtml("- item\n\n  | a |\n  | :-: |\n  | b |\n"),
        '<td style="text-align: center;">b</td>');
    testing.assertEqual(strings.contains(toXhtml($src), "align="), false);
}
func testHtmlTableCellsAreInline() {
    def src as string init "| a |\n| --- |\n| **b** & `c<d>` |";
    testing.assertEqual(
        toHtml($src),
        "<table><thead><tr><th>a</th></tr></thead><tbody><tr><td>" +
            "<strong>b</strong> &amp; <code>c&lt;d&gt;</code>" +
            "</td></tr></tbody></table>");
}
func testHtmlTableShortRowPads() {
    def src as string init "| A | B | C |\n| --- | --- | --- |\n| only |";
    testing.assertEqual(
        toHtml($src),
        "<table><thead><tr><th>A</th><th>B</th><th>C</th></tr></thead>" +
            "<tbody><tr><td>only</td><td></td><td></td></tr></tbody></table>");
}
func testAnsiTableAligns() {
    # Columns align to the widest cell; right column is right-padded, divider rules.
    def src as string init "| step | ms |\n| :--- | ---: |\n| parse | 12 |\n| render | 8 |";
    testing.assertEqual(
        ansi.strip(toAnsi($src)),
        "step   | ms\n-------+---\nparse  | 12\nrender |  8");
}
# Authored tables round-trip through the reader now.
func testTableRoundTripsToHtml() {
    def rows as list of list of string init [];
    $rows[] = ["1", "2"];
    def src as string init table(["A", "B"], ["left", "right"], $rows);
    testing.assertEqual(
        toHtml($src),
        "<table><thead><tr><th align=\"left\">A</th><th align=\"right\">B</th></tr></thead>" +
            "<tbody><tr><td align=\"left\">1</td><td align=\"right\">2</td></tr></tbody></table>");
}

# --- tablePretty (public) ---
func testTablePrettyAligns() {
    def messy as string init "| Name | Score |\n|:-|-:|\n| Ada | 95 |\n| Grace | 8 |";
    testing.assertEqual(
        tablePretty($messy),
        "| Name  | Score |\n| :---- | ----: |\n| Ada   |    95 |\n| Grace |     8 |");
}
func testTablePrettyPreservesOtherLines() {
    def src as string init "# Title\n\n| a | b |\n| - | - |\n| 1 | 2 |\n\ntail | pipe not a table";
    def out as string init tablePretty($src);
    # Non-table lines pass through byte-for-byte.
    testing.assertTrue(strings.startsWith($out, "# Title\n\n"));
    testing.assertTrue(strings.endsWith($out, "\ntail | pipe not a table"));
    testing.assertContains($out, "| a   | b   |");
}
func testTablePrettyIdempotent() {
    def src as string init "| a | b |\n| --- | --- |\n| x\\|y | z |";
    def once as string init tablePretty($src);
    testing.assertEqual(tablePretty($once), $once);
    # Escaped pipe survives.
    testing.assertContains($once, "x\\|y");
}
func testTablePrettyNoTableUnchanged() {
    def src as string init "just a paragraph\nwith two lines";
    testing.assertEqual(tablePretty($src), $src);
}

# --- link href sanitization (XSS) ---
func testToHtmlNeutralizesJavascriptLink() {
    def out as string init toHtml("[click](javascript:alert(1))");
    testing.assertContains($out, "href=\"#\"");
    testing.assertFalse(strings.contains($out, "href=\"javascript"));
}
func testToHtmlKeepsSafeLink() {
    def out as string init toHtml("[post](https://example.com/x)");
    testing.assertContains($out, "href=\"https://example.com/x\"");
}

# --- public document tree: reader (parse + accessors) ---
func testParseDocumentRoot() {
    def doc as doctree.Node init parse("# H\n\ntext\n");
    testing.assertEqual(doctree.typeOf($doc), "document");
    testing.assertEqual(len(doctree.children($doc)), 2);
}
func testReaderHeadingLevelText() {
    def doc as doctree.Node init parse("## Hello *world*\n");
    def h as doctree.Node init doctree.get($doc, "heading");
    testing.assertEqual(doctree.typeOf($h), "heading");
    testing.assertEqual(doctree.level($h), 2);
    # text flattens the inline children (the emphasis contributes "world").
    testing.assertEqual(doctree.text($h), "Hello world");
}
func testReaderLinkAttrs() {
    def doc as doctree.Node init parse("see [site](https://example.com \"home\")\n");
    def a as doctree.Node init doctree.get($doc, "paragraph/link");
    testing.assertEqual(doctree.attr($a, "href"), "https://example.com");
    testing.assertEqual(doctree.attr($a, "title"), "home");
    testing.assertEqual(doctree.text($a), "site");
}
func testReaderCodeLanguage() {
    def doc as doctree.Node init parse("```python\nprint(1)\n```\n");
    def c as doctree.Node init doctree.get($doc, "code");
    testing.assertEqual(doctree.attr($c, "lang"), "python");
    testing.assertEqual(doctree.text($c), "print(1)");
}
func testReaderOrderedList() {
    def doc as doctree.Node init parse("1. a\n2. b\n");
    def l as doctree.Node init doctree.get($doc, "list");
    testing.assertEqual(doctree.attr($l, "ordered"), "true");
    testing.assertEqual(len(doctree.findAll($l, "item")), 2);
}
func testReaderUnorderedList() {
    def doc as doctree.Node init parse("- a\n- b\n- c\n");
    def l as doctree.Node init doctree.get($doc, "list");
    testing.assertEqual(doctree.attr($l, "ordered"), "false");
    testing.assertEqual(len(doctree.findAll($l, "item")), 3);
}
func testReaderTableCellAlign() {
    def doc as doctree.Node init parse("| A | B |\n|:--|--:|\n| 1 | 2 |\n");
    def t as doctree.Node init doctree.get($doc, "table");
    # The header is row[1]; its second cell is right-aligned.
    def cell as doctree.Node init doctree.get($t, "row[1]/cell[2]");
    testing.assertEqual(doctree.attr($cell, "align"), "right");
}
func testReaderNestedListItem() {
    def doc as doctree.Node init parse("- top\n  - nested\n");
    def item as doctree.Node init doctree.get($doc, "list/item");
    testing.assertTrue(doctree.has($item, "list"));
}
func testSelectorWildcardAndIndex() {
    def doc as doctree.Node init parse("# a\n\n# b\n\n# c\n");
    testing.assertEqual(len(doctree.findAll($doc, "*")), 3);
    testing.assertEqual(doctree.text(doctree.get($doc, "heading[2]")), "b");
}
func testTextFlattensDescendants() {
    def doc as doctree.Node init parse("a **bold** and `code`\n");
    def p as doctree.Node init doctree.get($doc, "paragraph");
    testing.assertEqual(doctree.text($p), "a bold and code");
}
func testGetMissingIsEmptyNode() {
    def doc as doctree.Node init parse("just text\n");
    testing.assertEqual(doctree.typeOf(doctree.get($doc, "table")), "");
    testing.assertFalse(doctree.has($doc, "table"));
}

# --- public document tree: render (from the tree) ---
func testRenderHtmlMatchesToHtml() {
    def src as string init "# H\n\ntext with [x](http://a) and `c`\n\n- one\n- two\n";
    testing.assertEqual(doctree.render("html", parse($src)), toHtml($src));
}
func testRenderAnsiMatchesToAnsi() {
    def src as string init "# H\n\n| A | B |\n|--|--|\n| 1 | 2 |\n";
    testing.assertEqual(doctree.render("ansi", parse($src)), toAnsi($src));
}
func testRenderRoundTripTransform() {
    # parse -> rewrite a link's url -> render: the new url appears, the old is gone.
    def doc as doctree.Node init parse("go [here](http://old.example)\n");
    def docKids as list of doctree.Node init doctree.children($doc);
    def para as doctree.Node init $docKids[0];
    def pkids as list of doctree.Node init doctree.children($para);
    def j as int init 0;
    while ($j < len($pkids)) {
        if (doctree.typeOf($pkids[$j]) == "link") {
            $pkids[$j].url = "http://new.example";
        }
        $j = $j + 1;
    }
    $para.children = $pkids;
    $docKids[0] = $para;
    $doc.children = $docKids;
    def out as string init doctree.render("html", $doc);
    testing.assertContains($out, "http://new.example");
    testing.assertFalse(strings.contains($out, "old.example"));
}
func deepBlockConversion() {
    # A depth past the cap is a catchable "limit" error, not a stack overflow.
    parse(strings.replicate("> ", 150) + "x");
}
func testDepthCapThrows() {
    testing.assertThrows("deepBlockConversion", "limit");
}
func deepInline() {
    toHtml("x " + strings.replicate("*", 70) + "a" + strings.replicate("*", 70) + " y");
}
# Inline nesting past the cap throws rather than dropping the outer formatting.
# On jennifer-tiny the interpreter's value nesting cap (64, two levels per
# doctree node) stops the tree near 29 inline levels, before the module's cap
# of 32: there the error is the interpreter's (kind "limit" too) and the depth
# that must still nest fully is 24.
func testInlineDepthCapThrows() {
    testing.assertThrows("deepInline", "limit");
    def levels as int init INLINE_MAX_DEPTH;
    if (meta.BUILD == "tinygo") {
        $levels = 24;
    } else {
        def msg as string init "";
        try {
            deepInline();
        } catch (e) {
            $msg = $e.message;
        }
        testing.assertEqual($msg, "markdown: inline nesting too deep (over 32 levels)");
    }
    def h as string init toHtml(
        strings.replicate("**", $levels) + "a" + strings.replicate("**", $levels));
    testing.assertEqual(strings.count($h, "<strong>"), $levels);
    testing.assertFalse(strings.contains($h, "*"));
}
# Code spans bind tighter than link brackets (CommonMark 6.3 / 6.6).
func testCodeSpanBindsTighterThanBrackets() {
    testing.assertEqual(toHtml("[foo`](/uri)`"), "<p>[foo<code>](/uri)</code></p>");
    testing.assertEqual(toHtml("[foo`][ref]`\n\n[ref]: /uri"), "<p>[foo<code>][ref]</code></p>");
    testing.assertEqual(toHtml("[foo`]`](/u)"), "<p><a href=\"/u\">foo<code>]</code></a></p>");
    testing.assertEqual(toHtml("`[a`](/b)"), "<p><code>[a</code>](/b)</p>");
}
func admOf(md as string) {
    return doctree.children(parse($md))[0];
}
# The marker is structure: it opens the block and is not part of what it says.
func testAMarkerOpensAnAdmonition() {
    def n as doctree.Node init admOf("> [!NOTE]\n> body one.\n");
    testing.assertEqual(doctree.typeOf($n), "admonition");
    testing.assertEqual(doctree.attr($n, "kind"), "note");
    testing.assertEqual(doctree.attr($n, "title"), "");
    testing.assertEqual(doctree.text($n), "body one.");
}
func testEveryKindIsRecognised() {
    for (def kind in ALERT_KINDS) {
        def n as doctree.Node init admOf("> [" + "!" + strings.upper($kind) + "]\n> x\n");
        testing.assertEqual(doctree.typeOf($n), "admonition");
        testing.assertEqual(doctree.attr($n, "kind"), $kind);
    }
}
# GitHub writes the marker in capitals; a book that does not means the same
# thing.
func testTheMarkerIsCaseInsensitive() {
    testing.assertEqual(doctree.attr(admOf("> [!note]\n> x\n"), "kind"), "note");
    testing.assertEqual(doctree.attr(admOf("> [!Warning]\n> x\n"), "kind"), "warning");
}
# The title is the one thing only a parser can see: after the block is built,
# the line break behind it has been folded into a space and the title is
# indistinguishable from the first words of the body.
func testAMarkerCanCarryATitle() {
    def n as doctree.Node init admOf("> [!WARNING] Mind the gap\n> body.\n");
    testing.assertEqual(doctree.attr($n, "title"), "Mind the gap");
    testing.assertEqual(doctree.text($n), "body.");
}
func testAMarkerWithNoBodyIsStillAnAdmonition() {
    def n as doctree.Node init admOf("> [!TIP]\n");
    testing.assertEqual(doctree.typeOf($n), "admonition");
    testing.assertEqual(doctree.text($n), "");
}
# A sixth word, a marker that is not the whole of what precedes the title, or no
# marker at all: all quotations, which is what every renderer that has never
# heard of the syntax makes of them.
func testEverythingElseIsAQuotation() {
    for (def md in ["> [!NOTES]\n> x\n", "> [!NOTE]: x\n", "> [!]\n> x\n", "> quoted\n"]) {
        testing.assertEqual(doctree.typeOf(admOf($md)), "quote");
    }
}
# `kind` is the admonition alert kind and nothing else: on any other node - a
# code block, whose language shares the same backing field - it is empty.
func testKindIsEmptyOnNonAdmonition() {
    def code as doctree.Node init doctree.children(parse("```go\nx := 1\n```\n"))[0];
    testing.assertEqual(doctree.attr($code, "language"), "go");
    testing.assertEqual(doctree.attr($code, "kind"), "");
}
func testAnAdmonitionHoldsBlocks() {
    def n as doctree.Node init admOf("> [!NOTE]\n> lead\n>\n> - a\n> - b\n");
    testing.assertEqual(len(doctree.children($n)), 2);
    testing.assertEqual(doctree.typeOf(doctree.children($n)[0]), "paragraph");
    testing.assertEqual(doctree.typeOf(doctree.children($n)[1]), "list");
}
func testAnAdmonitionCanNest() {
    def outer as doctree.Node init admOf("> [!WARNING]\n> outer\n>\n> > [!TIP]\n> > inner\n");
    testing.assertEqual(doctree.attr($outer, "kind"), "warning");
    def inner as doctree.Node init doctree.children($outer)[1];
    testing.assertEqual(doctree.typeOf($inner), "admonition");
    testing.assertEqual(doctree.attr($inner, "kind"), "tip");
}
# The class names are the conventional ones, so a stylesheet written for another
# generator's callouts already matches.
func testAdmonitionHtml() {
    testing.assertEqual(
        toHtml("> [!TIP] Try this\n> body\n"),
        '<div class="admonition admonition-tip"><p class="admonition-title">Try this</p>' +
            "<p>body</p></div>");
    testing.assertContains(
        toHtml("> [!CAUTION]\n> body\n"),
        '<p class="admonition-title">Caution</p>');
}
# A terminal has no panel to draw, so the label carries the weight.
func testAdmonitionAnsi() {
    def out as string init toAnsi("> [!NOTE] Heads up\n> body\n");
    testing.assertContains($out, "Heads up");
    testing.assertContains($out, "body");
}
func testAdmonitionPdfRenders() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.quoteFill = doctree.gray(94);
    def out as bytes init toPdf("> [!NOTE]\n> body\n", $o);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}

# --- PDF rendering (markdown.toPdf, white-box) ---
func pdfMarker() {
    return encoding.encode("utf-8", "%PDF");
}
# pdfContains reports whether the PDF bytes contain an ASCII substring.
func pdfContains(b as bytes, needle as string) {
    def nb as bytes init encoding.encode("utf-8", $needle);
    return binary.contains($b, $nb);
}
# countPdfPages counts page objects by their one-per-page /MediaBox marker.
func countPdfPages(b as bytes) {
    def needle as bytes init encoding.encode("utf-8", "/MediaBox");
    def nl as int init len($needle);
    def count as int init 0;
    def idx as int init binary.indexOf($b, $needle);
    while ($idx >= 0) {
        $count = $count + 1;
        $idx = binary.indexOf($b, $needle, $idx + $nl);
    }
    return $count;
}

# --- options + metrics ---------------------------------------------
func testRenderProducesValidPdf() {
    def out as bytes init toPdf("# Hi\n\nA paragraph of text.\n");
    testing.assertTrue(len($out) > 100);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
# bytesEqual compares two byte arrays element-wise.
func bytesEqual(a as bytes, b as bytes) {
    if (len($a) != len($b)) {
        return false;
    }
    def i as int init 0;
    while ($i < len($a)) {
        if ($a[$i] != $b[$i]) {
            return false;
        }
        $i = $i + 1;
    }
    return true;
}
func testRenderPdfDocReturnsUsableDocument() {
    # renderPdfDoc hands back the laid-out pdf.Document so document-level work
    # (here a running footer with page numbers) can happen before serialization
    def tree as doctree.Node init parse("# One\n\nbody\n\n<!-- pagebreak -->\n\n# Two\n\nmore\n");
    def doc as pdf.Document init doctree.renderPdfDoc($tree, doctree.pdfDefaults());
    testing.assertEqual(len($doc.pages), 2);
    def lbl as pdf.PageLabel init pdf.pageLabel();
    $lbl.right = "%page%/%pages%";
    $doc = pdf.setFooter($doc, $lbl);
    def out as bytes init pdf.render($doc);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
    testing.assertEqual(countPdfPages($out), 2);
}
func testRenderPdfEqualsDocThenRender() {
    # renderPdf is exactly pdf.render(doctree.renderPdfDoc(...))
    def tree as doctree.Node init parse("# Title\n\nsome **body** text\n\n- a\n- b\n");
    def viaPdf as bytes init doctree.renderPdf($tree, doctree.pdfDefaults());
    def viaDoc as bytes init pdf.render(doctree.renderPdfDoc($tree, doctree.pdfDefaults()));
    testing.assertTrue(bytesEqual($viaPdf, $viaDoc));
}
# mdArrow builds U+2190 (LEFTWARDS ARROW, outside WinAnsi) from its UTF-8 bytes,
# so these tests need no non-ASCII glyph in the source.
func mdArrow() {
    def b as bytes;
    $b[] = 0xE2;
    $b[] = 0x86;
    $b[] = 0x90;
    return encoding.decode("utf-8", $b);
}
func testLongCodeLineFolds() {
    # a code line far wider than the page renders to a valid PDF (folded onto the
    # page rather than clipped at the right margin)
    def long as string init strings.replicate("abcdef/", 60);
    def md as string init "```\n" + $long + "\n```\n";
    def out as bytes init toPdf($md);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
    # the folded block is materially larger than the same line kept to one column
    def one as bytes init toPdf("```\nabcdef/\n```\n");
    testing.assertTrue(len($out) > len($one));
}
func testUnencodableCharRenders() {
    # a document containing a non-WinAnsi glyph renders instead of aborting; the
    # glyph is replaced by the default substitute
    def md as string init "# Arrow " + mdArrow() + " here\n\nbody " + mdArrow() + " text\n";
    def out as bytes init toPdf($md);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
    testing.assertTrue(len($out) > 100);
}
func testUnencodableInCodeAndTableRenders() {
    # the substitution reaches code blocks and table cells too
    def md as string init "```\ncode " + mdArrow() + "\n```\n\n| A | B |\n|--|--|\n| " + mdArrow() +
        " | y |\n";
    def out as bytes init toPdf($md);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
func testUnencodableSkipOption() {
    # an empty `unencodable` drops the glyph rather than substituting
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.unencodable = "";
    def md as string init "text " + mdArrow() + " end\n";
    def out as bytes init toPdf($md, $o);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
func testPageBreakNodeAddsPage() {
    # a pageBreak node forces a second page
    def doc as doctree.Node init parse("# One\n\ntext a\n");
    $doc.children[] = doctree.pageBreak();
    def more as doctree.Node init parse("more\n");
    for (def c in doctree.children($more)) {
        $doc.children[] = $c;
    }
    def out as bytes init doctree.renderPdf($doc, doctree.pdfDefaults());
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
    testing.assertEqual(countPdfPages($out), 2);
    # the same content without the break stays on one page
    def flat as bytes init toPdf("# One\n\ntext a\n\nmore\n");
    testing.assertEqual(countPdfPages($flat), 1);
}
func testPageBreakComment() {
    # a lone <!-- pagebreak --> comment parses to a page break
    def out as bytes init toPdf("a\n\n<!-- pagebreak -->\n\nb\n");
    testing.assertEqual(countPdfPages($out), 2);
}
func testCodeFillEnlargesOutput() {
    # a code fill / border draws a rectangle behind the block; default is unchanged
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.codeFill = doctree.gray(240);
    $o.codeBorder = doctree.gray(150);
    def filled as bytes init toPdf("```\ncode line\n```\n", $o);
    def plain as bytes init toPdf("```\ncode line\n```\n");
    testing.assertTrue(binary.startsWith($filled, pdfMarker()));
    testing.assertTrue(len($filled) > len($plain));
}
func testQuoteFillAndRule() {
    # a quote fill / rule draws behind the block; default output is unchanged
    def md as string init "> **A quoted note.** It matters.\n";
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.quoteFill = doctree.gray(240);
    $o.quoteRule = doctree.gray(120);
    def filled as bytes init toPdf($md, $o);
    def plain as bytes init toPdf($md);
    testing.assertTrue(binary.startsWith($filled, pdfMarker()));
    testing.assertTrue(len($filled) > len($plain));
}
func testPdfCreatorProducerMetadata() {
    # creator / producer reach the Info dictionary
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.creator = "Grimoire";
    $o.producer = "Grimoire 1.0";
    def out as bytes init toPdf("# Hi\n", $o);
    testing.assertTrue(pdfContains($out, "/Creator (Grimoire)"));
    testing.assertTrue(pdfContains($out, "/Producer (Grimoire 1.0)"));
}
func testPdfProducerDefaultKept() {
    # an empty producer keeps pdf's own default rather than blanking it
    def out as bytes init toPdf("# Hi\n");
    testing.assertTrue(pdfContains($out, "/Producer (Jennifer pdf)"));
}
func testRenderAllBlockTypes() {
    def md as string init "# H\n\ntext **b** *i* `c`\n\n- a\n- b\n  - nested\n\n1. one\n2. two\n" +
        "\n> quoted\n\n```\ncode\n```\n\n| A | B |\n|:--|--:|\n| 1 | 2 |\n";
    def out as bytes init toPdf($md);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
func testEmptyDocRendersBlankPdf() {
    def out as bytes init toPdf("");
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
func testRenderTreeOnParsedTree() {
    def doc as doctree.Node init parse("# Tree\n\nrendered via renderPdf.\n");
    def out as bytes init doctree.renderPdf($doc, doctree.pdfDefaults());
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
func testRenderWithA4Options() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.pageWidth = 595;
    $o.pageHeight = 842;
    def out as bytes init toPdf("# A4\n\nbody text\n", $o);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}
# Options made without fields are the omitted argument: doctree.PdfOptions
# declares pdfDefaults() as its field defaults.
func testEmptyOptionsAreOmitted() {
    def src as string init "# T\n\n$x$ and <b>raw</b>\n";
    def po as ParseOptions;
    testing.assertEqual(parse($src, $po), parse($src));
    def ho as HtmlOptions;
    testing.assertEqual(toHtml($src, $ho), toHtml($src));
    def pdfo as doctree.PdfOptions;
    testing.assertEqual($pdfo, doctree.pdfDefaults());
    testing.assertEqual(toPdf($src, $pdfo), toPdf($src));
}

# A long document overflows onto more pages, so it renders more bytes than a short
# one (a proxy for pagination without decoding the PDF).
func testLongDocumentPaginates() {
    def md as string init "# Long\n\n";
    def i as int init 0;
    while ($i < 80) {
        $md = $md + "Paragraph with several words that occupy a line of the body column area.\n\n";
        $i = $i + 1;
    }
    def long as bytes init toPdf($md);
    def short as bytes init toPdf("# Short\n\none line.\n");
    testing.assertTrue(len($long) > len($short));
}
func testHeadingAndTableFillRender() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.tableHeaderFill = doctree.gray(230);
    $o.headingStyles = [
        doctree.headingStyle(doctree.gray(205)),
        doctree.headingStyle(doctree.gray(225))
    ];
    def out as bytes init toPdf("# H1\n\n## H2\n\n| A | B |\n|--|--|\n| 1 | 2 |\n", $o);
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
}

# --- PDF metadata + bookmarks ---
func pdfHas(b as bytes, s as string) {
    return binary.contains($b, encoding.encode("utf-8", $s));
}
func testPdfMetadata() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.title = "My Report";
    $o.author = "Ada";
    def out as bytes init toPdf("# H\n\ntext\n", $o);
    testing.assertTrue(pdfHas($out, "/Title (My Report)"));
    testing.assertTrue(pdfHas($out, "/Author (Ada)"));
}
func testPdfBookmarks() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.bookmarkLevel = 2;
    def out as bytes init toPdf("# Intro\n\ntext\n\n## Sub\n\ntext\n", $o);
    testing.assertTrue(pdfHas($out, "/Type /Outlines"));
    testing.assertTrue(pdfHas($out, "/PageMode /UseOutlines"));
    testing.assertTrue(pdfHas($out, "/Title (Intro)"));
    testing.assertTrue(pdfHas($out, "/Title (Sub)"));
}
# A heading the standard-14 fonts cannot draw still names itself in the sidebar.
# The page falls back to the substitute because no glyph exists for it; the
# outline is a text string, not drawn text, so it keeps the heading whole. The
# escapes spell "Uber" with an umlaut and the Russian for "chapter".
func testPdfBookmarksKeepWhatThePageCannotDraw() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.bookmarkLevel = 1;
    def out as bytes init toPdf("# \u0413\u043b\u0430\u0432\u0430\n\ntext\n", $o);
    testing.assertTrue(pdfHas($out, "/Title <feff0413043b043004320430>"));
}
# The umlaut is inside WinAnsi, so the page draws it - and the bookmark, being
# UTF-16BE, spells it out rather than emitting the raw UTF-8 a viewer would read
# as two Latin-1 characters.
func testPdfBookmarksAreNotRawUtfEight() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.bookmarkLevel = 1;
    def out as bytes init toPdf("# \u00dcbersicht\n\ntext\n", $o);
    testing.assertTrue(pdfHas($out, "/Title <feff00dc00620065007200730069006300680074>"));
    testing.assertFalse(pdfHas($out, "/Title (\u00dcbersicht)"));
}
func testPdfBookmarkLevelDefaultsToNone() {
    def out as bytes init toPdf("# Intro\n\ntext\n");
    testing.assertFalse(pdfHas($out, "/Outlines"));
}
func testPdfBookmarkLevelExcludesDeeper() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.bookmarkLevel = 1;
    def out as bytes init toPdf("# Top\n\ntext\n\n## Deep\n\ntext\n", $o);
    testing.assertTrue(pdfHas($out, "/Title (Top)"));
    testing.assertFalse(pdfHas($out, "/Title (Deep)"));
}

# --- PDF images (markdown.toPdf picture embedding) ---
#
# An 8x6 opaque RGB PNG (base64), the same fixture pdf.j's own tests use. Kept
# small so the tests stay fast and the base64 stays readable.
func mdImgFixture() {
    return encoding.fromText("base64", MDIMGPNG);
}
# mdStripBytes mirrors what renderPdfDoc stores in Layout.placements: the image
# with its byte fields cleared (drawImage needs only the name + pixel dims).
func mdStripBytes(img as pdf.Image) {
    def light as pdf.Image init $img;
    def empty as bytes;
    $light.data = $empty;
    $light.smask = $empty;
    $light.hasSmask = false;
    return $light;
}
# A single-image paragraph draws (and embeds) the picture when the caller supplied
# its bytes for the URL.
func testPdfImageEmbeddedWhenSupplied() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.images["shot.png"] = pdf.loadImage("Shot", mdImgFixture());
    def withImg as bytes init toPdf("# T\n\n![a green box](shot.png)\n", $o);
    def fallback as bytes init toPdf("# T\n\n![a green box](shot.png)\n");
    testing.assertTrue(binary.startsWith($withImg, pdfMarker()));
    # Embedded as an image XObject, referenced from a page's resources.
    testing.assertTrue(pdfHas($withImg, "/Subtype /Image"));
    testing.assertTrue(pdfHas($withImg, "/XObject"));
    # Embedding the bytes makes it larger than the [alt]-text fallback.
    testing.assertTrue(len($withImg) > len($fallback));
}
# With no image supplied for the URL, the same source keeps the [alt] text and
# embeds no image.
func testPdfImageFallbackWhenAbsent() {
    def out as bytes init toPdf("# T\n\n![only alt](missing.png)\n");
    testing.assertTrue(binary.startsWith($out, pdfMarker()));
    testing.assertFalse(pdfHas($out, "/Subtype /Image"));
}
# Two images sharing a resource name would collide in the /XObject dict; the
# module rejects it up front.
func dupImageNames() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.images["a.png"] = pdf.loadImage("Same", mdImgFixture());
    $o.images["b.png"] = pdf.loadImage("Same", mdImgFixture());
    return toPdf("![x](a.png)\n\n![y](b.png)\n", $o);
}
func testPdfImageDuplicateNameThrows() {
    testing.assertThrows("dupImageNames", "doctree");
}
# the fenced language becomes class="language-x" and the full info string is
# kept on the node.
func testCodeLanguageClassAndInfo() {
    testing.assertContains(toHtml("```py\nx\n```\n"), '<code class="language-py">');
    testing.assertContains(toXhtml("```py\nx\n```\n"), '<code class="language-py">');
    testing.assertEqual(toHtml("```\ny\n```\n"), "<pre><code>y</code></pre>");
    def code as doctree.Node init doctree.children(parse('```py title="a.py"' + "\nx\n```\n"))[0];
    testing.assertEqual(doctree.attr($code, "lang"), "py");
    testing.assertEqual(doctree.attr($code, "info"), 'py title="a.py"');
}
# strikethrough (~~...~~), GFM. Nests; a space-flanked or single ~ stays literal.
func testStrikethrough() {
    testing.assertEqual(toHtml("a ~~withdrawn~~ b"), "<p>a <del>withdrawn</del> b</p>");
    testing.assertEqual(toHtml("~~**x**~~"), "<p><del><strong>x</strong></del></p>");
    testing.assertEqual(toHtml("a ~~ x ~~ b"), "<p>a ~~ x ~~ b</p>");
    # A space-flanked single tilde is neither strikethrough nor subscript.
    testing.assertEqual(toHtml("a ~ b"), "<p>a ~ b</p>");
    # An empty span must not form: a run of delimiters (ASCII art - a tilde snake
    # body, an `=` rule) stays literal instead of collapsing into empty <del>/<mark>.
    # (A line of tildes alone is a code fence.)
    testing.assertEqual(toHtml("a ~~~~~~"), "<p>a ~~~~~~</p>");
    testing.assertEqual(toHtml("======"), "<p>======</p>");
    testing.assertEqual(toHtml("<~~~~~~>"), "<p>&lt;~~~~~~&gt;</p>");
}
# task list items (GFM) -> a disabled checkbox + task-list-item class; the
# item node carries task / checked attrs; a plain item is untouched.
func testTaskList() {
    def m as string init "- [ ] todo\n- [x] done\n- plain\n";
    def out as string init toHtml($m);
    testing.assertContains(
        $out,
        '<li class="task-list-item"><input type="checkbox" disabled> todo</li>');
    testing.assertContains($out, 'disabled checked> done</li>');
    testing.assertContains($out, "<li>plain</li>");
    # XHTML self-closes the checkbox and expands the boolean attrs.
    testing.assertContains(toXhtml($m), 'type="checkbox" disabled="disabled" />');
    # Node attrs.
    def items as list of doctree.Node init doctree.children(doctree.children(parse($m))[0]);
    testing.assertEqual(doctree.attr($items[0], "task"), "true");
    testing.assertEqual(doctree.attr($items[0], "checked"), "false");
    testing.assertEqual(doctree.attr($items[1], "checked"), "true");
    testing.assertEqual(doctree.attr($items[2], "task"), "");
    # ANSI shows the checkbox glyph.
    testing.assertContains(toAnsi($m), "[x] done");
    # GFM requires a space after the marker: `[x]done` is an ordinary item.
    testing.assertContains(toHtml("- [x]done\n"), "<li>[x]done</li>");
}
# attribute lists {#id .class key="value"} on headings, links, and images.
func testAttributeLists() {
    testing.assertEqual(toHtml('## H {#anchor}' + "\n"), '<h2 id="anchor">H</h2>');
    testing.assertEqual(toHtml('# H {#id .a .b}' + "\n"), '<h1 id="id" class="a b">H</h1>');
    testing.assertContains(
        toHtml('[a](x){.btn target="_blank"}'),
        '<a href="x" class="btn" target="_blank">a</a>');
    testing.assertContains(
        toHtml('![alt](i.png){width="20"}'),
        '<img src="i.png" alt="alt" width="20">');
    # doctree.attr() reads them.
    def h as doctree.Node init doctree.children(parse('## T {#x .y}' + "\n"))[0];
    testing.assertEqual(doctree.attr($h, "id"), "x");
    testing.assertEqual(doctree.attr($h, "class"), "y");
    # A brace group that is not a valid attribute list stays literal text.
    testing.assertEqual(toHtml('## no {plain here}' + "\n"), '<h2>no {plain here}</h2>');
}
# SECURITY: a `{...}` attribute list is filtered through an allowlist, so
# untrusted Markdown cannot smuggle an event handler or inline style into the
# safe-by-default output. Unsafe names are dropped; safe ones (and the data-* /
# aria-* families) pass through.
func testAttributeListDropsUnsafe() {
    # on* event handlers and style are dropped on every renderer that reads attrs.
    testing.assertEqual(toHtml('# T {onclick="x()"}' + "\n"), "<h1>T</h1>");
    testing.assertEqual(toHtml('# T {style="color:red"}' + "\n"), "<h1>T</h1>");
    testing.assertEqual(
        toHtml('![a](i.png){onerror="steal()"}'),
        '<p><img src="i.png" alt="a"></p>');
    testing.assertEqual(toHtml('[t](x){onmouseover="x()"}'), '<p><a href="x">t</a></p>');
    # An unsafe key mixed with a safe one keeps only the safe one.
    testing.assertEqual(toHtml('# T {onclick="x()" title="ok"}' + "\n"), '<h1 title="ok">T</h1>');
    # data-* / aria-* are allowed through.
    testing.assertContains(toHtml('# T {data-x="1" aria-label="l"}' + "\n"), 'data-x="1"');
    testing.assertContains(toHtml('# T {data-x="1" aria-label="l"}' + "\n"), 'aria-label="l"');
    # A data-/aria- name whose tail is not a valid HTML attribute name must be
    # dropped, not passed to html.attr (which would throw and abort toHtml on
    # input the module documents as safe by default).
    testing.assertEqual(toHtml('[t](u){data-x"y=1}'), '<p><a href="u">t</a></p>');
    testing.assertEqual(toHtml('![a](u){data-é=1}'), '<p><img src="u" alt="a"></p>');
}
# highlight (==), subscript (~x~), superscript (^x^). ~~ stays strikethrough.
func testHighlightSubSup() {
    testing.assertEqual(toHtml("==important=="), "<p><mark>important</mark></p>");
    testing.assertEqual(toHtml("H~2~O"), "<p>H<sub>2</sub>O</p>");
    testing.assertEqual(toHtml("x^2^"), "<p>x<sup>2</sup></p>");
    testing.assertEqual(toHtml("~~gone~~"), "<p><del>gone</del></p>");
    # single = is literal (only == highlights).
    testing.assertEqual(toHtml("a = b"), "<p>a = b</p>");
    # A sub/sup span may not contain whitespace (pandoc): a stray caret / tilde
    # in prose or math stays literal instead of swallowing the rest of the line.
    testing.assertEqual(toHtml("x^2 + y^2 done"), "<p>x^2 + y^2 done</p>");
    testing.assertEqual(toHtml("a ~2 x cost~ b"), "<p>a ~2 x cost~ b</p>");
}
# definition lists (term / ": definition"), pandoc-style -> <dl><dt><dd>.
func testDefinitionList() {
    testing.assertEqual(
        toHtml("term\n: what it means\n"),
        "<dl><dt>term</dt><dd>what it means</dd></dl>");
    testing.assertContains(
        toHtml("Apple\n: a fruit\n: a company\n"),
        "<dd>a fruit</dd><dd>a company</dd>");
    def dl as doctree.Node init doctree.children(parse("term\n: def\n"))[0];
    testing.assertEqual(doctree.typeOf($dl), "definition_list");
    testing.assertEqual(doctree.typeOf(doctree.children($dl)[0]), "def_term");
    testing.assertEqual(doctree.typeOf(doctree.children($dl)[1]), "def_desc");
    testing.assertContains(toAnsi("term\n: def\n"), "def");
    # A mid-line colon is not a definition.
    testing.assertEqual(toHtml("a line\nwith a colon: here\n"), "<p>a line with a colon: here</p>");
}
# PERFORMANCE/DOS: a run of unmatched `[` / `![` must not make parseInline
# O(N^2) - toHtml is documented safe for untrusted Markdown. Bracket matches are
# precomputed in one pass, so a large adversarial run renders promptly (this test
# would time out under a per-`[` forward re-scan) and the brackets stay
# literal text, with no link / image produced.
func testUnmatchedBracketsLinear() {
    def out as string init toHtml(strings.replicate("[", 4000) + ")");
    testing.assertContains($out, "[[[");
    testing.assertTrue(not strings.contains($out, "<a "));
    def out2 as string init toHtml(strings.replicate("![", 4000) + ")");
    testing.assertTrue(not strings.contains($out2, "<img "));
}
# A nested bracket pair inside a link label still parses (the precompute balances
# nested `[...]`).
func testNestedBracketLink() {
    testing.assertEqual(toHtml("[a [b] c](http://x)"), '<p><a href="http://x">a [b] c</a></p>');
}
# CORRECTNESS + SECURITY: HTML entity references in text are decoded to their
# character in one pass over the raw text (then re-escaped by the renderer), so a
# named / numeric reference is not double-escaped - and the decode is safe:
# a numeric reference to a metacharacter becomes the escaped form, never an
# injected tag, and an escaped ampersand stays literal.
func testEntityDecoding() {
    testing.assertEqual(toHtml("&copy; 2026"), "<p>© 2026</p>"); # named -> character
    testing.assertEqual(toHtml("a&nbsp;b"), "<p>a b</p>"); # named nbsp
    # numeric reference to '<' decodes then RE-ESCAPES (never an injected '<')
    testing.assertEqual(toHtml("x &#60; y"), "<p>x &lt; y</p>");
    testing.assertEqual(toHtml("x &#x3c; y"), "<p>x &lt; y</p>"); # hex numeric
    # an escaped ampersand stays literal (not conflated with an entity)
    testing.assertEqual(toHtml("&amp;copy;"), "<p>&amp;copy;</p>");
    # metacharacter named entities decode then re-escape (safe)
    testing.assertEqual(toHtml("&lt;script&gt;"), "<p>&lt;script&gt;</p>");
    # an unrecognised reference is left verbatim (its & escapes)
    testing.assertEqual(toHtml("&notreal;"), "<p>&amp;notreal;</p>");
    testing.assertEqual(toHtml("a & b"), "<p>a &amp; b</p>"); # bare ampersand
}

# --- extended tree kinds (built by hand and by the rst module) ---
#
# The Markdown parser never builds these shapes; `rst` lowers into them. Each is
# checked through every renderer, and the PDF smoke test lays them all out.

# --- CommonMark block structure ---

func testSetextHeadings() {
    testing.assertEqual(toHtml("Title\n=====\n\nSub\n---\n"), "<h1>Title</h1><h2>Sub</h2>");
    testing.assertEqual(toHtml("two\nlines\n===\n"), "<h1>two lines</h1>");
}

func testAtxClosingSequence() {
    testing.assertEqual(toHtml("## H ##\n"), "<h2>H</h2>");
    testing.assertEqual(toHtml("# #5 #\n"), "<h1>#5</h1>");
    testing.assertEqual(toHtml("#5 bolt\n"), "<p>#5 bolt</p>");
}

func testTildeFencesAndInfo() {
    testing.assertEqual(
        toHtml("~~~py\nx\n~~~\n"),
        "<pre><code class=\"language-py\">x</code></pre>");
    # An unclosed fence runs to the end of its container.
    testing.assertEqual(
        toHtml("> ```\n> a\n\nb\n"),
        "<blockquote><pre><code>a</code></pre></blockquote><p>b</p>");
}

func testListItemsHoldBlocks() {
    testing.assertEqual(
        toHtml("- one\n\n  more of one\n- two\n"),
        "<ul><li><p>one</p><p>more of one</p></li><li><p>two</p></li></ul>");
    testing.assertEqual(
        toHtml("- item\n\n  ```\n  code\n  ```\n"),
        "<ul><li><p>item</p><pre><code>code</code></pre></li></ul>");
    testing.assertEqual(
        toHtml("- > quoted\n"),
        "<ul><li><blockquote><p>quoted</p></blockquote></li></ul>");
}

func testTightAndLooseLists() {
    testing.assertEqual(toHtml("- a\n- b\n"), "<ul><li>a</li><li>b</li></ul>");
    testing.assertEqual(toHtml("- a\n\n- b\n"), "<ul><li><p>a</p></li><li><p>b</p></li></ul>");
    # A blank line inside a nested quote does not loosen the list.
    testing.assertEqual(
        toHtml("* a\n  > b\n  >\n* c\n"),
        "<ul><li>a<blockquote><p>b</p></blockquote></li><li>c</li></ul>");
}

func testOrderedListStartAndDelimiter() {
    testing.assertEqual(
        toHtml("3. three\n4. four\n"),
        "<ol start=\"3\"><li>three</li><li>four</li></ol>");
    testing.assertEqual(toHtml("1) one\n2) two\n"), "<ol><li>one</li><li>two</li></ol>");
    # Only `1.` may interrupt a paragraph.
    testing.assertEqual(toHtml("text\n2. not a list\n"), "<p>text 2. not a list</p>");
}

func testLazyContinuation() {
    testing.assertEqual(toHtml("> a\nb\n"), "<blockquote><p>a b</p></blockquote>");
    testing.assertEqual(toHtml("- a\nb\n"), "<ul><li>a b</li></ul>");
}

func testIndentedCodeInsideItem() {
    testing.assertEqual(
        toHtml("- a\n\n      code\n"),
        "<ul><li><p>a</p><pre><code>code</code></pre></li></ul>");
}

func testHtmlBlockTypes() {
    testing.assertEqual(htmlStart("<script>"), 1);
    testing.assertEqual(htmlStart("<?php"), 3);
    testing.assertEqual(htmlStart("<!DOCTYPE html>"), 4);
    testing.assertEqual(htmlStart("<![CDATA[x"), 5);
    # A type 7 tag cannot interrupt a paragraph.
    testing.assertEqual(toHtml("a\n<span>\n"), "<p>a &lt;span&gt;</p>");
}

# --- CommonMark inlines ---

func testReferenceLinks() {
    def src as string init "[a][r], [r][] and [r].\n\n[R]: http://x \"T\"\n";
    testing.assertEqual(
        toHtml($src),
        "<p><a href=\"http://x\" title=\"T\">a</a>, <a href=\"http://x\" title=\"T\">r</a> and " +
            "<a href=\"http://x\" title=\"T\">r</a>.</p>");
    # A definition alone leaves no paragraph; an undefined label stays text.
    testing.assertEqual(toHtml("[x]: /u\n"), "");
    testing.assertEqual(toHtml("[nope]\n"), "<p>[nope]</p>");
}

func testHardAndSoftBreaks() {
    testing.assertEqual(toHtml("a  \nb\n"), "<p>a<br>b</p>");
    testing.assertEqual(toHtml("a\\\nb\n"), "<p>a<br>b</p>");
    testing.assertEqual(toHtml("a\nb\n"), "<p>a b</p>");
    testing.assertEqual(ansi.strip(toAnsi("a  \nb\n")), "a\nb");
}

func testBackslashEscapes() {
    testing.assertEqual(toHtml("\\*not em\\* \\# \\[x\\]\n"), "<p>*not em* # [x]</p>");
    testing.assertEqual(toHtml("\\q stays\n"), "<p>\\q stays</p>");
}

func testUnderscoreAndRuleOfThree() {
    testing.assertEqual(
        toHtml("_em_ __strong__ snake_case_word\n"),
        "<p><em>em</em> <strong>strong</strong> snake_case_word</p>");
    testing.assertEqual(toHtml("***x***\n"), "<p><em><strong>x</strong></em></p>");
    testing.assertEqual(toHtml("*a **b** c*\n"), "<p><em>a <strong>b</strong> c</em></p>");
}

func longDelimiterRun() {
    toHtml(strings.replicate("*", 8000) + "a" + strings.replicate("*", 8000));
}
# Each match on a long run adds an opener node to the same token: kept as an
# append, not a copy, so this is linear (a copy is quadratic: ~40 s for 8000). The
# 4000 levels it pairs then pass the inline nesting cap.
func testLongDelimiterRunNestsInOrder() {
    testing.assertEqual(
        toHtml("******x******\n"),
        "<p><strong><strong><strong>x</strong></strong></strong></p>");
    testing.assertEqual(
        toHtml("_**x**_ **_x_**\n"),
        "<p><em><strong>x</strong></em> <strong><em>x</em></strong></p>");
    testing.assertThrows("longDelimiterRun", "limit");
}

func testMultiBacktickCodeSpans() {
    testing.assertEqual(
        toHtml("`` a`b `` and ` x `\n"),
        "<p><code>a`b</code> and <code>x</code></p>");
}

func testAngleBracketDestination() {
    testing.assertEqual(
        toHtml("[a](<url with space>)\n"),
        "<p><a href=\"url with space\">a</a></p>");
}

func testNoLinksInsideLinks() {
    testing.assertEqual(toHtml("[a [b](c) d](e)\n"), "<p>[a <a href=\"c\">b</a> d](e)</p>");
}

func testInlineHtmlIsEscapedUnlessAllowed() {
    def src as string init "a <span class=\"x\">*b*</span> c\n";
    testing.assertEqual(toHtml($src), "<p>a &lt;span class=\"x\"&gt;<em>b</em>&lt;/span&gt; c</p>");
    def o as HtmlOptions;
    $o.allowRawHtml = true;
    testing.assertEqual(toHtml($src, $o), "<p>a <span class=\"x\"><em>b</em></span> c</p>");
    # Markup inside a tag is not parsed.
    testing.assertEqual(toHtml("x <a title=\"*y*\"> z\n", $o), "<p>x <a title=\"*y*\"> z</p>");
}

func testEntitiesHtml4AndNumeric() {
    testing.assertEqual(
        toHtml("&ouml; &AElig; &#0; &unknownname;\n"),
        "<p>ö Æ � &amp;unknownname;</p>");
}

func testCaseFoldedLabels() {
    testing.assertEqual(toHtml("[ẞ]\n\n[SS]: /url\n"), "<p><a href=\"/url\">ẞ</a></p>");
}

# --- footnotes (GFM) ---

func testFootnotesNumberByFirstReference() {
    def src as string init "A[^b] and[^a], again[^b].\n\n[^a]: First.\n[^b]: Second,\n" +
        "    continued.\n[^unused]: Never shown.\n";
    def out as string init toHtml($src);
    testing.assertContains($out, "A<a id=\"fnref-1\" class=\"footnote-reference\" href=\"#fn-1\"");
    testing.assertContains($out, "again<a id=\"fnref-1-2\"");
    testing.assertContains($out, "<aside id=\"fn-1\" class=\"footnote\" role=\"doc-footnote\">");
    testing.assertContains($out, "<p>Second, continued.</p>");
    testing.assertFalse(strings.contains($out, "Never shown"));
    def ks as list of doctree.Node init doctree.children(parse($src));
    testing.assertEqual($ks[len($ks) - 1].kind, "footnote");
    testing.assertEqual($ks[len($ks) - 1].attrs["label"], "2");
}

func testUndefinedFootnoteStaysText() {
    testing.assertEqual(toHtml("x[^zz]\n"), "<p>x[^zz]</p>");
    # `[^x]:` is a footnote definition, never a link definition.
    testing.assertEqual(toHtml("[^x]\n\n[^x]: http://u\n"), toHtml("[^x]\n\n[^x]: http://u\n"));
    testing.assertFalse(strings.contains(toHtml("[^x]\n\n[^x]: http://u\n"), "href=\"http://u\""));
}

func testFootnoteRendersToAnsiAndPdf() {
    def src as string init "See[^n].\n\n[^n]: The note.\n";
    testing.assertContains(ansi.strip(toAnsi($src)), "The note.");
    testing.assertTrue(len(toPdf($src)) > 500);
}

# --- linear on adversarial input ---

func testManyOpenersStayLinear() {
    # Thousands of unmatched openers of each kind must not go quadratic.
    def junk as string init strings.replicate("[*_`<&~", 3000);
    testing.assertTrue(len(toHtml($junk)) > 0);
}

# --- PDF fonts ---

# The standard-14 path's output is pinned by a digest, which covers the link
# annotations and named destinations (M31.23).
func testPdfStandard14Golden() {
    def md as string init "# Titel über → Greek α\n\nA **bold** and *italic* run with " +
        "`code`, a [link](https://x.y) and → arrows, ñ and 日本 text that wraps " +
        "over more than one line of the page column.\n\n## Lists\n\n1. one\n2. two\n" +
        "   - nested → item\n   - [x] done\n\n```\nlet x = \"→\"; # a long code line " +
        "that has to be folded because it runs past the right margin\n```\n\n" +
        "| Left | Right β |\n|:-----|------:|\n| a | 1 |\n| long cell text that wraps | → |\n\n" +
        "> quoted text\n\n> [!NOTE]\n> a note\n\n---\n\n![pic](p.png)\n\nText[^1].\n\n" +
        "[^1]: The note.\n\n<!-- pagebreak -->\n\n### After the break\n\ntail\n";
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.title = "Golden α";
    $o.author = "A";
    $o.bookmarkLevel = 3;
    $o.codeFill = doctree.gray(240);
    $o.quoteFill = doctree.gray(244);
    $o.quoteRule = doctree.gray(150);
    $o.tableHeaderFill = doctree.gray(232);
    $o.headingStyles = [doctree.headingStyle(doctree.gray(205))];
    $o.images["p.png"] = pdf.loadImage("Pic", encoding.fromText("base64", MDIMGPNG));
    def out as bytes init toPdf($md, $o);
    testing.assertEqual(
        encoding.toText("hex", hash.compute("sha256", pdfCanonical($out))),
        "c902f4769ce72dafa5888ef9fa52f57f18fee4295255f5934c6d00b2eef05cdc");
}

# pdfCanonical is a PDF with every FlateDecode stream inflated and every
# `/Length`, xref offset and `startxref` masked: the compressed bytes, and so
# every byte offset after them, depend on the Go release's DEFLATE encoder, the
# content does not, so the golden holds on any toolchain.
func pdfCanonical(pdf as bytes) {
    def parts as list of bytes;
    def open as bytes init encoding.encode("utf-8", ">>\nstream\n");
    def close as bytes init encoding.encode("utf-8", "\nendstream");
    def pos as int init 0;
    while (true) {
        def i as int init binary.indexOf($pdf, $open, $pos);
        if ($i < 0) {
            break;
        }
        def bodyStart as int init $i + len($open);
        def j as int init binary.indexOf($pdf, $close, $bodyStart);
        $parts[] = maskLengths($pdf[$pos..$bodyStart]);
        def body as bytes init $pdf[$bodyStart..$j];
        try {
            $body = compress.unpack("zlib", $body);
        } catch (e) {
            # Not zlib (a JPEG image stream): kept as written.
            if ($e.kind != "compress") {
                throw $e;
            }
        }
        $parts[] = $body;
        $pos = $j;
    }
    $parts[] = maskLengths($pdf[$pos..len($pdf)]);
    return binary.join($parts);
}

func maskLengths(b as bytes) {
    def text as string init encoding.decode("iso-8859-1", $b);
    # Compressed lengths shift every later object, so the xref offsets and
    # `startxref` differ between Go versions too.
    $text = regex.replace('/Length1? [0-9]+', $text, "/Length ?");
    $text = regex.replace('[0-9]{10} [0-9]{5} n', $text, "?????????? ????? n");
    $text = regex.replace('startxref\n[0-9]+', $text, "startxref\n?");
    return encoding.encode("iso-8859-1", $text);
}

# dejaVu returns the path of a DejaVu face on this machine, or "".
func dejaVu(file as string) {
    for (def dir in [
        "/usr/share/fonts/TTF/",
        "/usr/share/fonts/truetype/dejavu/",
        "/usr/share/fonts/dejavu/",
        "/usr/share/fonts/dejavu-sans-fonts/",
        "/usr/local/share/fonts/"
    ]) {
        if (fs.exists($dir + $file)) {
            return $dir + $file;
        }
    }
    return "";
}

# pdfToText runs pdftotext over the bytes, or returns "" when it is not
# installed.
func pdfToText(out as bytes) {
    try {
        def r as os.Result init os.run(["pdftotext", "-", "-"], $out);
        if ($r.exitCode == 0) {
            return $r.stdout;
        }
    } catch (e) {
        return "";
    }
    return "";
}

# With DejaVu faces Greek, Cyrillic and an arrow come back out of the PDF as
# written (a pdftotext round trip when it is installed, else the glyphs' code
# points); CJK, which DejaVu lacks, is reported. Skipped (passes without
# checking) on a machine without DejaVu Sans.
func testPdfDejaVuRoundTrip() {
    def sans as string init dejaVu("DejaVuSans.ttf");
    if ($sans == "") {
        return;
    }
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.bodyFace = pdf.loadFont("Sans", fs.readBytes($sans));
    $o.headingFace = $o.bodyFace;
    $o.boldFace = $o.bodyFace;
    def res as doctree.PdfResult init doctree.layoutPdf(
        parse("# Ελληνικά\n\n" +
            "Привет → **αβγ** 日本\n"),
        $o);
    testing.assertEqual(len($res.missing), 2);
    testing.assertEqual($res.missing[0].char, "日");
    testing.assertEqual($res.missing[1].char, "本");
    def txt as string init pdfToText(pdf.render($res.doc));
    if ($txt != "") {
        testing.assertContains($txt, "Ελληνικά");
        testing.assertContains($txt, "Привет → αβγ ??");
        return;
    }
    def cps as list of int init [];
    for (def gu in $res.doc.pages[0].glyphUses) {
        $cps[] = $gu.cp;
    }
    for (def cp in [0x395, 0x41f, 0x2192, 0x3b3]) {
        testing.assertContains($cps, $cp);
    }
}

# wideTable is a 100-column table with a header row and `rows` rows of empty
# cells: 102 + 101 * rows nodes, 100 holders and 100 texts among them.
func wideTable(rows as int) {
    return strings.replicate("|h", 100) + "|\n" + strings.replicate("|-", 100) + "|\n" +
        strings.replicate(strings.replicate("|", 101) + "\n", $rows);
}

func overBudgetBlocks() {
    blockParse(wideTable(1000), false, 0);
}

# One more paragraph whose inline markup pushes the document over the budget.
func overBudgetInline() {
    parse(wideTable(960) + "\n" + strings.replicate("*a* ", 1000) + "\n");
}

# The node budget is counted while the tree is built: the block pass stops at
# it, before any inline markup is parsed, and the inline pass counts the nodes
# it adds.
func testNodeBudgetCountedWhileParsing() {
    testing.assertEqual(MAX_DOC_NODES, 100000);
    testing.assertThrows("overBudgetBlocks", "limit");
    testing.assertThrows("overBudgetInline", "limit");
}

# A paragraph a tight list unwraps is not counted: 3,400 items are 6,802 nodes,
# and the block pass's budget count is the same without the document node
# (counting their paragraphs made it 10,201).
func testATightListCountsItsFinalNodes() {
    def src as string init strings.replicate("- x\n", 3400);
    testing.assertEqual(countNodes(parse($src)), 6802);
    testing.assertEqual(blockParse($src, false, 0).nodes, 6801);
}

func overSourceCap() {
    parse(strings.replicate("a", MAX_SOURCE + 1));
}

# A source over MAX_SOURCE characters is refused before it is parsed.
func testSourceCapThrows() {
    testing.assertEqual(MAX_SOURCE, 2097152);
    testing.assertThrowsArgs("parse", [strings.replicate("\n", MAX_LINES)], "limit");
    testing.assertThrows("overSourceCap", "limit");
}

# An attribute list's `align` (any key case) must be one the renderers take;
# anything else is a parse error naming the source line.
func badHeadingAlign() {
    parse("# A\n\n" + '## H {align=middle}' + "\n");
}

func badLinkAlign() {
    parse("text\n" + 'more [a](x){ALIGN="top"}' + "\n");
}

func badImageAlignInTable() {
    parse("| a |\n| --- |\n| b |\n" + '| ![i](p.png){Align=Left} |' + "\n");
}

func badSetextAlign() {
    parse('H {align=x}' + "\n===\n");
}

func testAttributeAlignChecked() {
    testing.assertThrows("badHeadingAlign", "markdown");
    testing.assertThrows("badLinkAlign", "markdown");
    testing.assertThrows("badImageAlignInTable", "markdown");
    testing.assertThrows("badSetextAlign", "markdown");
    def lines as list of string init [];
    try {
        badHeadingAlign();
    } catch (e) {
        $lines[] = $e.message;
    }
    try {
        badLinkAlign();
    } catch (e) {
        $lines[] = $e.message;
    }
    try {
        badImageAlignInTable();
    } catch (e) {
        $lines[] = $e.message;
    }
    try {
        badSetextAlign();
    } catch (e) {
        $lines[] = $e.message;
    }
    testing.assertEqual(
        $lines[0],
        "markdown: line 3: align must be left, right, center or justify, got \"middle\"");
    testing.assertContains($lines[1], "line 2: ");
    testing.assertContains($lines[2], "line 4: ");
    testing.assertContains($lines[3], "line 1: ");
    for (def a in ["left", "right", "center", "justify"]) {
        def h as doctree.Node init doctree.children(parse("## T \{align=" + $a + "\}\n"))[0];
        testing.assertEqual($h.attrs["align"], $a);
    }
}

func parseMillis(src as string) {
    def t0 as time.Time init time.now();
    parse($src);
    return time.milliseconds(time.sub(time.now(), $t0));
}

# Links carrying attribute lists parse in linear time: the align check counts
# the newlines before a link only when it refuses one. Rescanning the paragraph
# so far at every `{...}` costs about 8x the plain-link time for 4000 links.
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a rescan per link fails all three.
func testLinkAttrsLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def plain as int init parseMillis(strings.replicate("[a](u) ", 4000));
        def attrs as int init parseMillis(strings.replicate('[a](u){.c} ', 4000));
        if ($attrs < 3 * $plain + 500) {
            break;
        }
        $tries[] = "plain {$plain} ms, with attributes {$attrs} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    # The refusal still names the right line, many links into a paragraph.
    def msg as string init "";
    try {
        parse(strings.replicate('[a](u){.c} ', 200) + "\n" + strings.replicate('[a](u){.c} ', 200) +
            "\n" + '[b](v){align=up}' + "\n");
    } catch (e) {
        $msg = $e.message;
    }
    testing.assertEqual(
        $msg,
        "markdown: line 3: align must be left, right, center or justify, got \"up\"");
}

# ATX headings, setext headings and definition terms add their node without
# copying the parse state: 8 times the blocks take about 8 times as long (the
# state copy made it 64 times).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testHeadingsAndTermsLinearTime() {
    for (def unit in ["# h\n\n", "h\n=\n\n", "Term\n: def\n"]) {
        def tries as list of string init [];
        while (len($tries) < 3) {
            def small as int init parseMillis(strings.replicate($unit, 200));
            def big as int init parseMillis(strings.replicate($unit, 1600));
            if ($big < 16 * $small + 500) {
                break;
            }
            $tries[] = "200 in {$small} ms, 1600 in {$big} ms";
        }
        testing.assertEqual(
            "{$unit}: {$tries} within bound: {len($tries) < 3}",
            "{$unit}: {$tries} within bound: true");
    }
}

# A paragraph with many links parses in linear time: closing a link handed the
# whole scanner state to the delimiter pass by `return f($sc)`, which copied it
# once per link (64 KiB of prose with a link per line took 7.6 s, 256 KiB 125 s).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testLinksInOneParagraphLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillis(strings.replicate("see [a](b) and ", 150));
        def big as int init parseMillis(strings.replicate("see [a](b) and ", 1200));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "150 in {$small} ms, 1200 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# The adversarial inputs of the M31.14 measurements stay linear: unclosed
# link tails, code spans, emphasis openers, brackets and table rows.
func testAdversarialInlineLinearTime() {
    for (def unit in ["[a](", "`a ", "*a ", "[", "| x | y |\n"]) {
        def head as string init "";
        if (strings.startsWith($unit, "|")) {
            $head = "| a | b |\n|---|---|\n";
        }
        # Up to three attempts (timing is noisy on a loaded machine); a
        # quadratic cost fails all three.
        def tries as list of string init [];
        while (len($tries) < 3) {
            def small as int init parseMillisAny($head + strings.replicate($unit, 250));
            def big as int init parseMillisAny($head + strings.replicate($unit, 2000));
            if ($big < 16 * $small + 500) {
                break;
            }
            $tries[] = "250 in {$small} ms, 2000 in {$big} ms";
        }
        testing.assertEqual(
            "{$unit}: {$tries} within bound: {len($tries) < 3}",
            "{$unit}: {$tries} within bound: true");
    }
}

# Links mixed with unclosed `[` parse in linear time: closing a link
# deactivates only the `[` openers not already inactive (walking the whole
# bracket stack per link took 12 s for 4000 units).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testLinksAmongOpenBracketsLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillis(strings.replicate("[a](b) [", 500));
        def big as int init parseMillis(strings.replicate("[a](b) [", 4000));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "500 in {$small} ms, 4000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    # Earlier `[` openers stay inactive, `![` openers do not.
    testing.assertEqual(toHtml("[x [a](b) y](c)\n"), "<p>[x <a href=\"b\">a</a> y](c)</p>");
    testing.assertEqual(toHtml("![x [a](b) y](c)\n"), "<p><img src=\"c\" alt=\"x a y\"></p>");
}

# parseMillisAny is parseMillis for a source that may throw (any kind).
func parseMillisAny(src as string) {
    def t0 as time.Time init time.now();
    try {
        parse($src);
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    return time.milliseconds(time.sub(time.now(), $t0));
}

# Nested emphasis runs pair in linear time: the delimiter stack skips retired
# entries instead of rewalking and reclearing them (60 KB took 108 s).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a quadratic cost fails all three.
func testNestedEmphasisLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillisAny(
            strings.replicate("*a **a ", 200) + "b" + strings.replicate(" a** a*", 200));
        def big as int init parseMillisAny(
            strings.replicate("*a **a ", 1600) + "b" + strings.replicate(" a** a*", 1600));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "200 in {$small} ms, 1600 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    testing.assertEqual(
        toHtml(strings.replicate("*a **a ", 3) + "b" + strings.replicate(" a** a*", 3)),
        "<p><em>a <strong>a <em>a <strong>a <em>a <strong>a b a</strong> a</em> a</strong> a</em>" +
            " a</strong> a</em></p>");
}

# footnoteDoc is n footnote references, each to a note of its own.
func footnoteDoc(n as int) {
    def refs as list of string init [];
    def notes as list of string init [];
    for (def k in 0..$n) {
        $refs[] = "x[^{$k}]";
        $notes[] = "[^{$k}]: n\n";
    }
    return strings.join($refs, "") + "\n\n" + strings.join($notes, "");
}

# Linking footnote references carries an index, not the Notes maps, so 8 times
# the notes take about 8 times as long (the per-node map copy made it about 40).
# Timing is noisy on a loaded machine: up to three attempts, one within the
# bound passes; a map copy per node fails all three.
func testFootnotesLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init parseMillis(footnoteDoc(150));
        def big as int init parseMillis(footnoteDoc(1200));
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "150 in {$small} ms, 1200 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    testing.assertEqual(
        toHtml("a[^x] b[^y] c[^x]\n\n[^x]: X[^y]\n[^y]: Y\n"),
        toHtml("a[^x] b[^y] c[^x]\n\n[^y]: Y\n[^x]: X[^y]\n"));
}

# Adjacent text pieces (here a long run after each backslash escape) are
# joined once per text node, not grown with `+`: 3200 pieces of 600
# characters cost little more than the same text in one piece (the growing
# concatenation copied 3 GB). jennifer-tiny splits at most 262144 characters
# into a list, so there the pieces are 60 characters long.
func testTextMergeLinearTime() {
    def run as int init 600;
    if (meta.BUILD == "tinygo") {
        $run = 60;
    }
    def tail as string init strings.replicate("a", $run);
    # Up to three attempts (timing is noisy on a loaded machine); a growing
    # concatenation fails all three.
    def tries as list of string init [];
    while (len($tries) < 3) {
        def plain as int init parseMillis(strings.replicate("!" + $tail, 3200));
        def pieces as int init parseMillis(strings.replicate("\\!" + $tail, 3200));
        if ($pieces < 2 * $plain + 300) {
            break;
        }
        $tries[] = "one piece {$plain} ms, 3200 pieces {$pieces} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    testing.assertEqual(toHtml("a\\*b\\_c **d** e\\!"), "<p>a*b_c <strong>d</strong> e!</p>");
}

func emptyCodeSpan() {
    return style("code", "");
}
func linkUrlWithBreak() {
    return link("a", "/x\ny");
}

# Each authoring helper keeps its structure whatever the text holds, and reads
# back as that text: a fence or code span longer than any backtick run in it,
# a `<...>` destination and escaped brackets in a link, list items whose later
# lines are indented under them.
func testAuthorHelpersEscape() {
    testing.assertEqual(
        toHtml(codeBlock("a\n```\n# not code")),
        "<pre><code>a\n```\n# not code</code></pre>");
    testing.assertEqual(codeBlock("x = 1"), "```\nx = 1\n```");
    testing.assertEqual(toHtml(style("code", "a`b")), "<p><code>a`b</code></p>");
    testing.assertEqual(toHtml(style("code", "`x``")), "<p><code>`x``</code></p>");
    testing.assertEqual(toHtml(style("code", " a ")), "<p><code> a </code></p>");
    testing.assertEqual(toHtml(style("code", "a\n# b")), "<p><code>a # b</code></p>");
    testing.assertThrows("emptyCodeSpan", "value");
    testing.assertEqual(
        toHtml(link("x [y] \\", "/a b(c)<d>")),
        "<p><a href=\"/a b(c)&lt;d&gt;\">x [y] \\</a></p>");
    testing.assertEqual(toHtml(link("a\n# b", "u")), "<p><a href=\"u\">a # b</a></p>");
    testing.assertThrows("linkUrlWithBreak", "value");
    testing.assertEqual(
        toHtml(bullets(["one\n# two", "b\n\nc"])),
        "<ul><li><p>one</p><h1>two</h1></li><li><p>b</p><p>c</p></li></ul>");
    testing.assertEqual(
        toHtml(numbered(["x", "y\n```\nz\n```"])),
        "<ol><li>x</li><li>y<pre><code>z</code></pre></li></ol>");
    testing.assertEqual(
        toHtml(numbered(["a", "b", "c", "d", "e", "f", "g", "h", "i", "j\n- k"])),
        toHtml("1. a\n2. b\n3. c\n4. d\n5. e\n6. f\n7. g\n8. h\n9. i\n10. j\n    - k"));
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
        "# Title \{#top\}\n\nSome *emphasis*, **strong**, `code`, ~~gone~~ and " +
            "[a](https://x.dev \"t\").\n",
        "- one\n- two\n  - nested\n\n1. a\n2. b\n\n- [x] done\n- [ ] open\n",
        "> quote\n> more\n\n```go\nfunc main() \{\}\n```\n\n---\n\n<div>raw</div>\n",
        "| a | b |\n|:--|--:|\n| 1 | 2 |\n\nText with a footnote[^1].\n\n[^1]: The note.\n",
        "One  \nline two\\\nthree ![alt](img.png) <span>x</span> &amp; *a **b** c*\n",
        "Term\n: Definition\n\n> [!NOTE]\n> An alert.\n"
    ];
    for (def src in $docs) {
        normalForm(parse($src));
    }
}

# --- maths and underline (M31.3) ---

func mathOn() as ParseOptions {
    def o as ParseOptions;
    $o.math = true;
    return $o;
}

# mathKinds lists each inline node of a one-paragraph document as kind:text.
func mathKinds(src as string) as list of string {
    def out as list of string init [];
    for (def c in parse($src, mathOn()).children[0].children) {
        $out[] = $c.kind + ":" + doctree.text($c);
    }
    return $out;
}

# Maths is off by default: `$` is text, as CommonMark has it.
func testDollarIsTextByDefault() {
    testing.assertEqual(toHtml("$x$ and\n\n$$\ny\n$$\n"), "<p>$x$ and</p><p>$$ y $$</p>");
}

# Inline: an opening `$` needs a non-space after it, the next `$` closes when
# a non-space precedes it and no digit follows; else the opener is text.
func testInlineMathRules() {
    testing.assertEqual(mathKinds('a $x^2$ b'), ["text:a ", "math_inline:x^2", "text: b"]);
    testing.assertEqual(mathKinds('$5 and $10'), ['text:$5 and $10']);
    testing.assertEqual(mathKinds('$ x$ y'), ['text:$ x$ y']);
    testing.assertEqual(mathKinds('$x $ y'), ['text:$x $ y']);
    testing.assertEqual(mathKinds('$x$1 $y$'), ['text:$x$1 ', "math_inline:y"]);
    testing.assertEqual(mathKinds('x $$a+b$$ c'), ["text:x ", "math_inline:a+b", "text: c"]);
    # TeX keeps its backslashes, and an escaped `$` inside does not close.
    testing.assertEqual(mathKinds('$\alpha \$ \{x\}$'), ['math_inline:\alpha \$ \{x\}']);
    # Emphasis characters inside are TeX, not markup.
    testing.assertEqual(mathKinds('$a*b*c$ *d*'), ["math_inline:a*b*c", "text: ", "emphasis:d"]);
    # An escaped `$` and a code span come first.
    testing.assertEqual(mathKinds('\$x$ `$y$`'), ['text:$x$ ', 'codespan:$y$']);
    testing.assertEqual(mathKinds('`a $b` c$'), ['codespan:a $b', 'text: c$']);
}

# Block: `$$` opens a fence that a `$$` line closes; text after the opener is
# the first line, and `$$x$$` alone is one line.
func testDisplayMath() {
    def doc as doctree.Node init parse(
        "$$\n\\frac\{1\}\{2\}\n  x\n$$\n\n  $$ a\nb\n$$\n\n$$c$$\n",
        mathOn());
    testing.assertEqual(len($doc.children), 3);
    testing.assertEqual($doc.children[0].kind, "math");
    testing.assertEqual($doc.children[0].text, '\frac{1}{2}' + "\n  x");
    testing.assertEqual($doc.children[1].text, "a\nb");
    testing.assertEqual($doc.children[2].text, "c");
    testing.assertEqual(
        doctree.render("html", parse("Text\n$$\nx<y\n$$\n", mathOn())),
        "<p>Text</p><div class=\"math\">\\[x&lt;y\\]</div>");
    # Unclosed, it runs to the end of its container, as a code fence does.
    def open as doctree.Node init parse("> $$\n> x\n\nafter\n", mathOn());
    testing.assertEqual($open.children[0].children[0].kind, "math");
    testing.assertEqual($open.children[1].kind, "paragraph");
}

# --- source positions (M31.4) ---
use json;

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

# Every block kind starts where its first character is (tabs in the
# indentation expanded); a table cell's column is not tracked.
func testBlockPositions() {
    def src as string init "# Head\n\nPara one\ncontinued\n\n> quote\n> - item a\n" +
        ">   more\n\n1. one\n2. two\n\n   para in two\n\n```py\ncode\n```\n\n    icode\n\n" +
        "---\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |\n\nTerm\n: Def\n\n> [!NOTE]\n> body\n\n" +
        "[x]: http://e\nSetext\n======\n\nText[^1].\n\n[^1]: Note.\n\n<div>\nraw\n</div>\n\n" +
        "- [ ] task\n\n<!-- pagebreak -->\n";
    testing.assertEqual(
        positions(parse($src)),
        [
            "heading 1:1",
            "paragraph 3:1",
            "quote 6:1",
            "paragraph 6:3",
            "list 7:3",
            "item 7:3",
            "list 10:1",
            "item 10:1",
            "paragraph 10:4",
            "item 11:1",
            "paragraph 11:4",
            "paragraph 13:4",
            "code 15:1",
            "code 19:5",
            "thematic_break 21:1",
            "table 23:3",
            "row 23:3",
            "cell 23:0",
            "cell 23:0",
            "row 25:3",
            "cell 25:0",
            "cell 25:0",
            "definition_list 27:1",
            "def_term 27:1",
            "def_desc 28:1",
            "admonition 30:1",
            "paragraph 31:3",
            "heading 34:1",
            "paragraph 37:1",
            "html_block 41:1",
            "list 45:1",
            "item 45:1",
            "page_break 47:1",
            "footnote 39:1",
            "paragraph 39:7"
        ]);
}

# A paragraph's link reference definitions move it to the line after them; a
# lazy continuation does not move it; a tab in the indentation counts to its
# 4-column stop.
func testPositionsAfterRefsAndTabs() {
    testing.assertEqual(positions(parse("[a]: /x\n[b]: /y\nText\n")), ["paragraph 3:1"]);
    testing.assertEqual(positions(parse("> a\nlazy\n")), ["quote 1:1", "paragraph 1:3"]);
    testing.assertEqual(positions(parse("-\tx\n")), ["list 1:1", "item 1:1"]);
    testing.assertEqual(
        positions(parse("- a\n\n\t```\n\tx\n\t```\n")),
        ["list 1:1", "item 1:1", "paragraph 1:3", "code 3:5"]);
}

# The CommonMark spec's tab examples (1-11): a tab is expanded only as far as
# block structure consumes it.
func testSpecTabExamples() {
    testing.assertEqual(toHtml("\tfoo\tbaz\t\tbim\n"), "<pre><code>foo\tbaz\t\tbim</code></pre>");
    testing.assertEqual(toHtml("  \tfoo\tbaz\t\tbim\n"), "<pre><code>foo\tbaz\t\tbim</code></pre>");
    testing.assertEqual(toHtml("    a\ta\n    ὐ\ta\n"), "<pre><code>a\ta\nὐ\ta</code></pre>");
    testing.assertEqual(toHtml("  - foo\n\n\tbar\n"), "<ul><li><p>foo</p><p>bar</p></li></ul>");
    testing.assertEqual(
        toHtml("- foo\n\n\t\tbar\n"),
        "<ul><li><p>foo</p><pre><code>  bar</code></pre></li></ul>");
    testing.assertEqual(
        toHtml(">\t\tfoo\n"),
        "<blockquote><pre><code>  foo</code></pre></blockquote>");
    testing.assertEqual(toHtml("-\t\tfoo\n"), "<ul><li><pre><code>  foo</code></pre></li></ul>");
    testing.assertEqual(toHtml("    foo\n\tbar\n"), "<pre><code>foo\nbar</code></pre>");
    testing.assertEqual(
        toHtml(" - foo\n   - bar\n\t - baz\n"),
        "<ul><li>foo<ul><li>bar<ul><li>baz</li></ul></li></ul></li></ul>");
    testing.assertEqual(toHtml("#\tFoo\n"), "<h1>Foo</h1>");
    testing.assertEqual(toHtml("*\t*\t*\t\n"), "<hr>");
}

# Code and HTML lines keep a tab after the indentation block structure
# consumes; a tab that indentation splits leaves its remaining spaces.
func testTabsStayInCodeAndHtml() {
    testing.assertEqual(parse("```\n\tx\n```\n").children[0].text, "\tx");
    testing.assertEqual(parse("    \tx\n").children[0].text, "\tx");
    testing.assertEqual(parse("<div>\n\tx\n</div>\n").children[0].text, "<div>\n\tx\n</div>");
    testing.assertEqual(parse(">\t<div>\n").children[0].children[0].text, "  <div>");
    testing.assertEqual(parse("> ```\n>\tx\n").children[0].children[0].text, "  x");
    testing.assertEqual(
        parse("- ```\n  \tx\n  ```\n").children[0].children[0].children[0].text,
        "\tx");
    testing.assertEqual(
        parse("- a\n\n\t```\n\t\tx\n\t```\n").children[0].children[0].children[1].text,
        "\tx");
    testing.assertEqual(parse("```\n\t\n```\n").children[0].text, "\t");
    # A list marker inside a quote counts its tab stops from the line's start.
    testing.assertEqual(
        toHtml("> -\t\tfoo\n"),
        "<blockquote><ul><li><pre><code>foo</code></pre></li></ul></blockquote>");
    testing.assertEqual(
        parse("$$\n\tx\n$$\n", ParseOptions{math: true, frontMatter: false}).children[0].text,
        "\tx");
}

# twTabNode is a code, html_block or math node of `text`.
func twTabNode(kind as string, text as string) as doctree.Node {
    def n as doctree.Node init twKind($kind, []);
    $n.text = $text;
    return $n;
}

# Code, HTML and TeX lines indented by tabs write and read back as they were,
# at the top level and inside a list item and a quote.
func testWriteRoundTripsLeadingTabs() {
    def alt as WriteOptions init twDefault();
    $alt.onLoss = "refuse";
    $alt.bullet = "*";
    def leaves as list of doctree.Node init [
        twTabNode("code", "\tx\n  \ty\n\t\tz"),
        twTabNode("html_block", "<div>\n\tx</div>"),
        twTabNode("math", "\tx \\\\\n\t\ty")
    ];
    for (def leaf in $leaves) {
        def item as doctree.Node init twKind("item", [$leaf]);
        def trees as list of doctree.Node init [
            twKind("document", [$leaf]),
            twKind("document", [twKind("list", [$item])]),
            twKind("document", [twKind("quote", [$leaf])])
        ];
        for (def t in $trees) {
            def n as doctree.Node init doctree.normalize($t);
            testing.assertTrue(twBack($n, twDefault(), true, false) == $n);
            testing.assertTrue(twBack($n, $alt, true, false) == $n);
        }
    }
}

# A tree read with positions writes JSON version 2 and reads back equal.
func testPositionsSurviveJson() {
    def doc as doctree.Node init parse("# A\n\n- b\n");
    def v as json.Value init doctree.toJson($doc);
    testing.assertEqual(json.asInt($v, "/doctree"), 2);
    testing.assertEqual(json.asInt($v, "/root/children/1/line"), 3);
    testing.assertTrue(doctree.fromJson(json.decode(json.encode($v))) == $doc);
}

# --- metadata (M31.2) ---

func fmOn() as ParseOptions {
    def o as ParseOptions;
    $o.frontMatter = true;
    return $o;
}

func fmParse(src as string) {
    parse($src, fmOn());
}

# With frontMatter, an opening YAML block fills the root's meta and its lines
# keep their numbers; without it, `---` is a thematic break as in CommonMark.
func testFrontMatterOption() {
    def src as string init "---\ntitle: Notes\nsubtitle: On things\nauthors:\n  - name: Ada\n" +
        "  - Bob\ndate: 2026-12-09\nlanguage: de\nkeywords: a, b\nversion: 2\n" +
        "draft: true\nnested: [1, 2]\n---\n# Head\n";
    def doc as doctree.Node init parse($src, fmOn());
    testing.assertEqual($doc.meta.title, "Notes");
    testing.assertEqual($doc.meta.subtitle, "On things");
    testing.assertEqual($doc.meta.authors, ["Ada", "Bob"]);
    testing.assertEqual($doc.meta.date, "2026-12-09");
    testing.assertEqual($doc.meta.lang, "de");
    testing.assertEqual($doc.meta.keywords, ["a", "b"]);
    testing.assertEqual($doc.meta.extra, {"version": "2", "draft": "true"});
    testing.assertEqual(positions($doc), ["heading 14:1"]);
    def plain as doctree.Node init parse($src);
    testing.assertEqual($plain.children[0].kind, "thematic_break");
    testing.assertEqual(len($plain.meta.authors), 0);
    # No closing line: Markdown as usual. `...` closes too.
    testing.assertEqual(parse("---\ntitle: x\n", fmOn()).children[0].kind, "thematic_break");
    testing.assertEqual(parse("---\ntitle: x\n...\nText\n", fmOn()).meta.title, "x");
    testing.assertEqual(parse("---\n---\nText\n", fmOn()).children[0].line, 3);
}

# Front matter is read strictly: YAML that does not decode, a top level that is
# not a mapping, a known key of the wrong shape, two spellings of one key.
func testFrontMatterIsChecked() {
    for (def bad in [
        "---\ntitle: [unclosed\n---\n",
        "---\n- a\n---\n",
        "---\ntitle: [a]\n---\n",
        "---\nauthors: \{x: 1\}\n---\n",
        "---\nauthors:\n  - [a]\n---\n",
        "---\nkeywords: \{a: 1\}\n---\n",
        "---\nauthor: A\nauthors: [B]\n---\n",
        "---\nlang: en\nlanguage: de\n---\n"
    ]) {
        testing.assertThrowsArgs("fmParse", [$bad], "markdown");
    }
    testing.assertEqual(frontMatterMeta("author: Ada\n").authors, ["Ada"]);
    testing.assertEqual(frontMatterMeta("").title, "");
    testing.assertEqual(frontMatterMeta("title: ~\n").title, "");
}

# The metadata reaches a standalone HTML page's head and the PDF Info
# dictionary, and the JSON form.
func testFrontMatterReachesHtmlAndPdf() {
    def doc as doctree.Node init parse(
        "---\ntitle: A & B\nauthor: Ada\nlang: en\n---\nText\n",
        fmOn());
    def h as doctree.HtmlOptions;
    $h.standalone = true;
    def page as string init doctree.renderHtml($doc, $h);
    testing.assertContains($page, "<html lang=\"en\">");
    testing.assertContains($page, "<title>A &amp; B</title>");
    testing.assertContains($page, "<meta name=\"author\" content=\"Ada\">");
    testing.assertContains($page, "<body>\n<p>Text</p>\n</body>");
    def info as map of string to string init
        doctree.layoutPdf($doc, doctree.pdfDefaults()).doc.info;
    testing.assertEqual($info["Title"], "A & B");
    testing.assertEqual($info["Author"], "Ada");
    testing.assertTrue(doctree.fromJson(doctree.toJson($doc)) == $doc);
}

# --- writing Markdown (M31.5) ---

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

# Sources whose trees the writer must write back as themselves: the normal
# form corpus above and every other construct `parse` reads.
def const TW_SAMPLES as list of string init [
    "# Title \{#top\}\n\nSome *emphasis*, **strong**, `code`, ~~gone~~ and " +
        "[a](https://x.dev \"t\").\n",
    "- one\n- two\n  - nested\n\n1. a\n2. b\n\n- [x] done\n- [ ] open\n",
    "> quote\n> more\n\n```go\nfunc main() \{\}\n```\n\n---\n\n<div>raw</div>\n",
    "| a | b |\n|:--|--:|\n| 1 | 2 |\n\nText with a footnote[^1].\n\n[^1]: The note.\n",
    "One  \nline two\\\nthree ![alt](img.png) <span>x</span> &amp; *a **b** c*\n",
    "Term\n: Definition\n\n> [!NOTE]\n> An alert.\n",
    "a*b*c and _x_ and snake_case_word and 2*3 = 6 and a == b ==mark== H~2~O x^2^\n",
    "# Heading with `code` and \\# hash #\n\nSetext\n======\n\n1) one\n2) two\n\n3. three\n\n" +
        "* star\n+ plus\n",
    "Para with \\* \\_ \\` \\[ \\] \\< \\& \\\\ escapes and &copy; and &#x41;.\n\n- loose\n\n" +
        "- list\n\n  second para\n",
    "<!-- pagebreak -->\n\n***\n\n    indented code\n\n~~~\nwith ``` inside\n~~~\n",
    "[ref][r] and <https://auto.dev> and <me@x.dev> and ![i](p.png \"T\")\{width=\"5\" .c\}\n\n" +
        "[r]: /url \"Title\"\n",
    "Term 1\n: Def 1\n: Def 2\n\nTerm 2\n: - a list\n  - in def\n",
    "> [!WARNING] Mind\n> - a list in it\n\n## Two \{.c key=\"v w\"\}\n\n- [ ] \n\n  ```\n" +
        "  code in a task\n  ```\n",
    "A [^n] and [^m] again [^n].\n\n[^m]: M.\n\n[^n]: N with\n\n    two paragraphs.\n"
];

# twTree is a sample's tree in normal form, read with maths and front matter
# when it holds them.
func twTree(src as string, math as bool, fm as bool) as doctree.Node {
    return doctree.normalize(parse($src, ParseOptions{math: $math, frontMatter: $fm}));
}

# twBack is `write` of a tree read back in normal form.
func twBack(t as doctree.Node, o as WriteOptions, math as bool, fm as bool) as doctree.Node {
    return twTree(write($t, $o), $math, $fm);
}

func twDefault() as WriteOptions {
    def o as WriteOptions;
    return $o;
}

# Every sample reads back as itself, with every option set either way and
# paragraphs wrapped narrow and wide.
func testWriteRoundTripsSamples() {
    def alt as WriteOptions init twDefault();
    $alt.width = 16;
    $alt.bullet = "*";
    $alt.emphasis = "_";
    $alt.strong = "__";
    $alt.headingStyle = "setext";
    $alt.onLoss = "refuse";
    def wide as WriteOptions init twDefault();
    $wide.width = 72;
    for (def src in TW_SAMPLES) {
        def t as doctree.Node init twTree($src, false, false);
        testing.assertTrue(twBack($t, twDefault(), false, false) == $t);
        testing.assertTrue(twBack($t, $alt, false, false) == $t);
        testing.assertTrue(twBack($t, $wide, false, false) == $t);
    }
}

# Maths needs ParseOptions.math to read back, metadata ParseOptions.frontMatter.
func testWriteRoundTripsMathAndMeta() {
    def src as string init "---\ntitle: \"T: \\\"q\\\"\"\nauthors: [Ada, \"B, C\"]\n" +
        "date: 2026-12-10\n" +
        "lang: de\nkeywords: [a, b]\nextra: \"1\"\n---\n\nInline $x^2$ and $$ y $$ and \\$5.\n\n" +
        "$$\na = b\n$$\n";
    def t as doctree.Node init twTree($src, true, true);
    testing.assertEqual($t.meta.authors, ["Ada", "B, C"]);
    testing.assertTrue(twBack($t, twDefault(), true, true) == $t);
    testing.assertTrue(strings.startsWith(
        write($t, twDefault()),
        "---\ntitle: \"" +
            "T: \\\"q\\\"\"\n"));
}

# The docs tree: each page reads back as itself (run from the repository root;
# skipped elsewhere).
func testWriteRoundTripsDocs() {
    for (def f in ["docs/modules/markdown.md", "docs/modules/doctree.md", "docs/glossary.md"]) {
        if (not fs.exists($f)) {
            return;
        }
        def t as doctree.Node init twTree(fs.readString($f), false, false);
        testing.assertTrue(twBack($t, twDefault(), false, false) == $t);
    }
}

func twPara(kids as list of doctree.Node) as doctree.Node {
    return doctree.Node{
        kind: "document",
        children: [
            doctree.Node{
                kind: "paragraph",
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
            }
        ],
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

func twKind(kind as string, kids as list of doctree.Node) as doctree.Node {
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

# Text that markup could take reads back as text wherever it stands: every
# ASCII punctuation character alone, doubled and between words, at a line's
# start and end, in a paragraph, a heading, a cell, an emphasis and a link.
func testWriteEscapesText() {
    def punct as list of string init strings.chars('!"#$%&()*+,-./:;<=>?@[\]^_`{|}~' + "'");
    def texts as list of string init [
        "1. not a list",
        "- not",
        "+ not",
        "# not",
        "> not",
        ": not",
        "=== ",
        "| a | b |",
        "a  b",
        " lead",
        "trail ",
        "\u00a0nb",
        "x\ny",
        "\t",
        "\{#id\}",
        "[x]: /u",
        "[^1]",
        "<b>",
        "&amp;",
        "a\\",
        "\\",
        "\uE000"
    ];
    for (def c in $punct) {
        $texts[] = $c;
        $texts[] = $c + $c;
        $texts[] = "a" + $c + "b " + $c + " c" + $c;
    }
    for (def s in $texts) {
        def link as doctree.Node init twKind("link", [twText($s)]);
        $link.url = $s;
        $link.title = $s;
        def h as doctree.Node init twKind("heading", [twText($s)]);
        $h.level = 2;
        def cell as doctree.Node init twKind("cell", [twText($s)]);
        $cell.align = "none";
        def docs as list of doctree.Node init [
            twPara([twText($s)]),
            twPara([twText("a "), twKind("emphasis", [twText($s)]), twText(" b")]),
            twPara([$link]),
            twKind("document", [$h]),
            twKind("document", [twKind("table", [twKind("row", [$cell])])])
        ];
        for (def d in $docs) {
            def t as doctree.Node init doctree.normalize($d);
            testing.assertTrue(twBack($t, twDefault(), false, false) == $t);
        }
    }
    testing.assertEqual(
        write(twPara([twText("*a* # b_c [d] 1. e")]), twDefault()),
        "\\*a\\* # b_c \\[d\\] 1. e\n");
    testing.assertEqual(write(twPara([twText("1. a")]), twDefault()), "&#49;. a\n");
}

# Emphasis takes the other delimiter where the preferred one cannot open or
# close, and a run next to a run of the same character takes the other.
func testWriteChoosesDelimiters() {
    def t as doctree.Node init twPara([
        twText("a "),
        twKind("emphasis", [twText("b")]),
        twKind("emphasis", [twText("c")]),
        twText(" d")
    ]);
    def o as WriteOptions init twDefault();
    $o.emphasis = "_";
    testing.assertEqual(write($t, $o), "a _b_*c* d\n");
    testing.assertEqual(write($t, twDefault()), "a *b*_c_ d\n");
    # Inside a word `_` cannot open: `*` stands in.
    testing.assertEqual(
        write(twPara([twText("a"), twKind("emphasis", [twText("b")])]), $o),
        "a*b*\n");
}

func twWriteOf(t as doctree.Node) {
    write($t, twDefault());
}

# twRefusal is the message `write` refuses `t` with ("" when it writes it).
func twRefusal(t as doctree.Node) as string {
    try {
        write($t, twDefault());
    } catch (e) {
        testing.assertEqual($e.kind, "doctree");
        return $e.message;
    }
    return "";
}

# Every construct Markdown cannot express is refused, naming the node.
func testWriteRefusals() {
    def lb as doctree.Node init twKind("line_block", [twKind("line", [twText("x")])]);
    testing.assertEqual(
        twRefusal(twKind("document", [$lb, $lb])),
        "markdown.write: /root/children/0: markdown has no line_block (onLoss \"refuse\"; 1 more)");
    def tbl as doctree.Node init twKind("table", [twKind("row", [twKind("cell", [twText("a")])])]);
    $tbl.title = "T";
    testing.assertEqual(
        twRefusal(twKind("document", [$tbl])),
        "markdown.write: /root/children/0: markdown has no title on a table (onLoss \"refuse\")");
    def p as doctree.Node init twKind("paragraph", [twText("a")]);
    $p.attrs = {"id": "x"};
    testing.assertTrue(strings.contains(
        twRefusal(twKind("document", [$p])),
        "has no attribute \"id\" on a paragraph"));
    def cases as map of string to doctree.Node init {
        "no delimiter of this emphasis": twPara([
            twText("a"),
            twKind("emphasis", [twText("(b)")]),
            twText("c")
        ]),
        "subscript of text without spaces": twPara([twKind("subscript", [twText("a b")])]),
        "a code span cannot hold": twPara([
            doctree.Node{
                kind: "codespan",
                text: "a\nb",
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
        "a line break cannot be written here": twPara([
            twText("a"),
            doctree.Node{
                kind: "line_break",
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
        ]),
        "markdown table cell holds inline content only": twKind(
            "document",
            [
                twKind(
                    "table",
                    [twKind("row", [twKind("cell", [twKind("paragraph", [twText("a")])])])])
            ]),
        "the header's cells": twKind(
            "document",
            [twKind("table", [twKind("row", [twKind("cell", [])]), twKind("row", [])])]),
        "aligns whole columns": twKind(
            "document",
            [
                twKind(
                    "table",
                    [
                        twKind(
                            "row",
                            [
                                doctree.Node{
                                    kind: "cell",
                                    align: "left",
                                    level: 0,
                                    text: "",
                                    lang: "",
                                    ordered: false,
                                    url: "",
                                    title: "",
                                    attrs: {},
                                    children: [],
                                    line: 0,
                                    col: 0,
                                    meta: TW_META
                                }
                            ]),
                        twKind(
                            "row",
                            [
                                doctree.Node{
                                    kind: "cell",
                                    align: "right",
                                    level: 0,
                                    text: "",
                                    lang: "",
                                    ordered: false,
                                    url: "",
                                    title: "",
                                    attrs: {},
                                    children: [],
                                    line: 0,
                                    col: 0,
                                    meta: TW_META
                                }
                            ])
                    ])
            ]),
        "this item's inline content": twKind(
            "document",
            [
                twKind(
                    "list",
                    [
                        twKind("item", [twText("a")]),
                        twKind("item", [twKind("paragraph", [twText("b")])])
                    ])
            ]),
        "holding one paragraph": twKind(
            "document",
            [
                twKind(
                    "definition_list",
                    [
                        twKind("def_term", [twText("t")]),
                        twKind("def_desc", [twKind("paragraph", [twText("d")])])
                    ])
            ]),
        "an alert of kind note": twKind(
            "document",
            [
                doctree.Node{
                    kind: "admonition",
                    lang: "danger",
                    children: [twKind("paragraph", [twText("x")])],
                    level: 0,
                    text: "",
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
        "an alert's title": twKind(
            "document",
            [
                doctree.Node{
                    kind: "admonition",
                    lang: "note",
                    title: " t",
                    children: [],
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
        "a link cannot hold a link": twPara([
            doctree.Node{
                kind: "link",
                url: "u",
                children: [
                    doctree.Node{
                        kind: "link",
                        url: "v",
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
                ],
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
        "an attribute list cannot hold": twPara([
            doctree.Node{
                kind: "link",
                url: "u",
                attrs: {"k": "a\"b"},
                children: [twText("x")],
                level: 0,
                text: "",
                lang: "",
                ordered: false,
                title: "",
                align: "",
                line: 0,
                col: 0,
                meta: TW_META
            }
        ]),
        "markdown maths cannot hold": twPara([
            doctree.Node{
                kind: "math_inline",
                text: "a$b",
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
        "a $$ block": twKind(
            "document",
            [
                doctree.Node{
                    kind: "math",
                    text: "a\n$$\nb",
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
        "a fence's info string": twKind(
            "document",
            [
                doctree.Node{
                    kind: "code",
                    lang: "go",
                    text: "x",
                    attrs: {"info": "go\nx"},
                    level: 0,
                    ordered: false,
                    url: "",
                    title: "",
                    align: "",
                    children: [],
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "footnotes are numbered by": twKind(
            "document",
            [
                doctree.Node{
                    kind: "footnote",
                    attrs: {"label": "a b"},
                    children: [twKind("paragraph", [twText("x")])],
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
        "a term is written on one line": twKind(
            "document",
            [
                twKind(
                    "definition_list",
                    [
                        twKind(
                            "def_term",
                            [
                                twText("a"),
                                doctree.Node{
                                    kind: "line_break",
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
                                },
                                twText("b")
                            ]),
                        twKind("def_desc", [twText("d")])
                    ])
            ]),
        "does not read back as written": twPara([
            doctree.Node{
                kind: "html_inline",
                text: "<div>",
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
            },
            twText(" x")
        ]),
        "a table needs a header row": twKind("document", [twKind("table", [twKind("row", [])])]),
        "raw inline HTML cannot hold U+E000": twPara([
            doctree.Node{
                kind: "html_inline",
                text: "<b \uE000>",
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
        "an empty strong": twPara([
            twKind(
                "strong",
                [
                    doctree.Node{
                        kind: "html_inline",
                        text: "",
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
                ])
        ])
    };
    for (def want in $cases) {
        def got as string init twRefusal(doctree.normalize($cases[$want]));
        if (not strings.contains($got, $want)) {
            testing.assertEqual($got, $want);
        }
    }
    def fm as doctree.Node init twKind("document", [twKind("paragraph", [twText("x")])]);
    $fm.meta.extra = {"title": "x"};
    testing.assertTrue(strings.contains(
        twRefusal($fm),
        "/root/meta/extra/title: front matter gives this key"));
    def h as doctree.Node init doctree.Node{
        kind: "heading",
        level: 1,
        children: [
            twText("a"),
            doctree.Node{
                kind: "line_break",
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
            },
            twText("b")
        ],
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
    testing.assertTrue(strings.contains(
        twRefusal(twKind("document", [$h])),
        "a line break cannot be written here"));
    def o as WriteOptions init twDefault();
    $o.headingStyle = "setext";
    testing.assertEqual(write(twKind("document", [$h]), $o), "a\\\nb\n===\n");
}

func twWriteWith(o as WriteOptions) {
    write(twPara([twText("x")]), $o);
}

# A bad option is refused before anything is written.
func testWriteOptionsChecked() {
    for (def k in 0..6) {
        def bad as WriteOptions init twDefault();
        match ($k) {
            when 0 { $bad.width = -1; }
            when 1 { $bad.bullet = "x"; }
            when 2 { $bad.emphasis = "-"; }
            when 3 { $bad.strong = "*"; }
            when 4 { $bad.headingStyle = "x"; }
            else { $bad.onLoss = "keep"; }
        }
        testing.assertThrowsArgs("twWriteWith", [$bad], "doctree");
    }
}

# WriteOptions declares its bullet, delimiters and heading style; an
# explicit "" is refused.
func testWriteOptionsDefaults() {
    def o as WriteOptions;
    testing.assertEqual(
        [$o.bullet, $o.emphasis, $o.strong, $o.headingStyle],
        ["-", "*", "**", "atx"]);
    for (def k in 0..4) {
        def bad as WriteOptions init $o;
        match ($k) {
            when 0 { $bad.bullet = ""; }
            when 1 { $bad.emphasis = ""; }
            when 2 { $bad.strong = ""; }
            else { $bad.headingStyle = ""; }
        }
        testing.assertThrowsArgs("twWriteWith", [$bad], "doctree");
    }
}

# Under "drop" what Markdown lacks is left out and the rest written.
func testWriteDrop() {
    def lb as doctree.Node init twKind("line_block", [twKind("line", [twText("x")])]);
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    def t as doctree.Node init twKind(
        "document",
        [$lb, twKind("paragraph", [twText("a"), twKind("cite", [twText("c")])])]);
    testing.assertEqual(write($t, $o), "a\n");
}

# twBoth writes `src`'s tree under "refuse" and "drop" and checks both give
# `want`, which reads back as the tree.
func twBoth(src as string, want as string) {
    def t as doctree.Node init twTree($src, false, false);
    def d as WriteOptions init twDefault();
    $d.onLoss = "drop";
    testing.assertEqual(write($t, twDefault()), $want);
    testing.assertEqual(write($t, $d), $want);
    testing.assertTrue(twTree($want, false, false) == $t);
}

# A styled run's delimiter is chosen with its neighbours in view: `*a*`
# before `**b**c` left `__`, which cannot close before `c` ("refuse" threw,
# "drop" lost `b`); `_a_` lets `**` follow.
func testWriteDelimitersAcrossNeighbours() {
    twBoth("_a_**b**c\n", "_a_**b**c\n");
    twBoth("*a*__b__ c\n", "*a*__b__ c\n");
    twBoth("x**a**_b_*c*\n", "x**a**_b_*c*\n");
    def o as WriteOptions init twDefault();
    $o.emphasis = "_";
    $o.strong = "__";
    testing.assertEqual(write(twTree("_a_**b**c\n", false, false), $o), "_a_**b**c\n");
}

# An opener that can also close does not stand inside an open run of the
# same delimiter: `**` after `^` would close the outer `**` ("drop" wrote
# `**\&\*\^**\`x**\&\&**`, which reads back as two strong runs).
func testWriteInnerRunDoesNotCloseOuter() {
    twBoth("**&*^__`x__&&**\n", "**\\&\\*\\^__\\`x__\\&\\&**\n");
    twBoth("*(_[a]_)*\n", "*(_\\[a\\]_)*\n");
}

# Under "drop" the output is read back too: what is left out is a part a
# loss names (an attribute rather than its link), and the rest reads back as
# the tree without it.
func testWriteDropReadsBack() {
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    def em as doctree.Node init twKind("emphasis", [twText("(b)")]);
    testing.assertEqual(write(twPara([twText("a"), $em, twText("c")]), $o), "ac\n");
    def ln as doctree.Node init twKind("link", [twText("x")]);
    $ln.url = "u";
    $ln.attrs = {"title": "q\"", "lang": "de"};
    testing.assertEqual(write(twPara([$ln]), $o), "[x](<u>)\{lang=\"de\"\}\n");
}

# twNestedAtEdge reports a styled run holding a styled run first or last.
func twNestedAtEdge(n as doctree.Node) as bool {
    def styled as list of string init [
        "emphasis",
        "strong",
        "strikethrough",
        "highlight",
        "subscript",
        "superscript"
    ];
    def k as int init len($n.children);
    if (lists.contains($styled, $n.kind) and $k > 0 and
        (lists.contains($styled, $n.children[0].kind) or
        lists.contains($styled, $n.children[$k - 1].kind))) {
        return true;
    }
    for (def c in $n.children) {
        if (twNestedAtEdge($c)) {
            return true;
        }
    }
    return false;
}

# Random inline Markdown reads back as itself after `write`. "refuse" may
# throw only for a styled run nested at the edge of another that needs a
# delimiter run shared with it (`***`), which the writer does not write;
# "drop" then still writes the rest, and otherwise writes the same text.
func testWriteRoundTripsRandomInline() {
    def toks as list of string init [
        "*",
        "*",
        "_",
        "_",
        "**",
        "__",
        "a",
        "b",
        " ",
        "&",
        "^",
        "`",
        "~",
        "~~",
        "==",
        "[",
        "](u)",
        "!",
        "(",
        ")",
        ".",
        "\\",
        "\n"
    ];
    def d as WriteOptions init twDefault();
    $d.onLoss = "drop";
    def seed as int init 12345;
    def refused as int init 0;
    def runs as int init 800;
    for (def r in 0..$runs) {
        $seed = ($seed * 1103515245 + 12345) % 2147483648;
        def parts as list of string init [];
        for (def j in 0..1 + ($seed // 65536) % 24) {
            $seed = ($seed * 1103515245 + 12345) % 2147483648;
            $parts[] = $toks[($seed // 65536) % len($toks)];
        }
        def src as string init strings.join($parts, "") + "\n";
        def t as doctree.Node init twTree($src, false, false);
        def got as string init "";
        def msg as string init "";
        try {
            $got = write($t, twDefault());
        } catch (e) {
            $msg = $e.message;
        }
        def dropped as string init write($t, $d);
        if ($msg == "") {
            def same as bool init twTree($got, false, false) == $t;
            testing.assertEqual("{$src}: {$same}", "{$src}: true");
            testing.assertEqual($dropped, $got);
        } else {
            $refused = $refused + 1;
            def delim as bool init strings.contains($msg, "no delimiter of this");
            def edge as bool init twNestedAtEdge($t);
            testing.assertEqual("{$src}: {$delim} {$edge}", "{$src}: true true");
        }
    }
    testing.assertTrue($refused * 20 < $runs);
}

# twCollect gathers the kinds, fields and attributes a tree holds, as
# "kind", "kind field" and "kind attrs/name".
func twCollect(n as doctree.Node, into as map of string to bool) as map of string to bool {
    $into[$n.kind] = true;
    if ($n.level != 0) {
        $into[$n.kind + " level"] = true;
    }
    if ($n.text != "") {
        $into[$n.kind + " text"] = true;
    }
    if ($n.lang != "") {
        $into[$n.kind + " lang"] = true;
    }
    if ($n.ordered) {
        $into[$n.kind + " ordered"] = true;
    }
    if ($n.url != "") {
        $into[$n.kind + " url"] = true;
    }
    if ($n.title != "") {
        $into[$n.kind + " title"] = true;
    }
    if ($n.align != "" and $n.align != "none") {
        $into[$n.kind + " align"] = true;
    }
    for (def a in $n.attrs) {
        $into[$n.kind + " attrs/" + $a] = true;
    }
    for (def c in $n.children) {
        $into = twCollect($c, $into);
    }
    return $into;
}

# The table lists exactly what the writer writes: every kind, field and named
# attribute it lists occurs in a sample that reads back as itself, and every
# kind it does not list is refused as a loss.
func testWriteCapsMatchWriter() {
    def seen as map of string to bool init {};
    for (def src in TW_SAMPLES) {
        $seen = twCollect(twTree($src, false, false), $seen);
    }
    $seen = twCollect(twTree("$x$\n\n$$\ny\n$$\n", true, false), $seen);
    def missing as list of string init [];
    for (def kind in WRITE_CAPS.kinds) {
        def kc as doctree.KindCaps init WRITE_CAPS.kinds[$kind];
        def want as list of string init [$kind];
        for (def f in $kc.fields) {
            if (not strings.startsWith($f, "meta/")) {
                $want[] = $kind + " " + $f;
            }
        }
        for (def a in $kc.attrs) {
            $want[] = $kind + " attrs/" + $a;
        }
        for (def w in $want) {
            if (not maps.has($seen, $w)) {
                $missing[] = $w;
            }
        }
    }
    testing.assertEqual($missing, []);
    for (def kind in [
        "line_block",
        "citation",
        "figure",
        "topic",
        "rubric",
        "container",
        "toc",
        "span",
        "cite",
        "abbr",
        "underline",
        "citation_ref"
    ]) {
        def n as doctree.Node init twKind($kind, [twText("x")]);
        testing.assertFalse(maps.has(WRITE_CAPS.kinds, $kind));
        testing.assertTrue(len(doctree.losses(twKind("document", [$n]), WRITE_CAPS)) > 0);
    }
}

# Extensions (M31.9): a container or span with an `x-<owner>-<name>` class is
# refused, left out under "drop", or written by the caller's hook.
func twCallout(n as doctree.Node) as string {
    if ($n.kind == "span") {
        return "<kbd>" + doctree.text($n) + "</kbd>";
    }
    return "<aside>" + doctree.text($n) + "</aside>";
}

func testWriteExtensions() {
    def box as doctree.Node init doctree.Node{
        kind: "container",
        attrs: {"class": "x-acme-callout", "data-tone": "warm"},
        children: [twKind("paragraph", [twText("Hi")])],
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
    def t as doctree.Node init twKind(
        "document",
        [$box, twKind("paragraph", [twText("a "), $key])]);
    testing.assertEqual(
        twRefusal($t),
        "markdown.write: /root/children/0: markdown has no extension container " +
            "(onLoss \"refuse\"; 1 more)");
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    testing.assertEqual(write($t, $o), "a&#32;\n");
    def h as WriteOptions init twDefault();
    $h.extension = twCallout;
    testing.assertEqual(write($t, $h), "<aside>Hi</aside>\n\na <kbd>K</kbd>\n");
}

# tkDemote and tkLink are the kind of change transformKinds is for: one kind
# rewritten, every other node returned as it is.
func tkDemote(n as doctree.Node) as doctree.Node {
    if ($n.kind == "heading" and $n.level < 6) {
        $n.level = $n.level + 1;
    }
    return $n;
}

func tkLink(n as doctree.Node) as doctree.Node {
    if ($n.kind == "link") {
        $n.url = "https://mirror.example" + $n.url;
    }
    return $n;
}

func testTransformKindsOverTheSamplesIsTransform() {
    for (def src in TW_SAMPLES) {
        def tree as doctree.Node init parse($src);
        testing.assertTrue(doctree.transformKinds($tree, tkDemote, ["heading"]) ==
            doctree.transform($tree, tkDemote));
        testing.assertTrue(doctree.transformKinds($tree, tkLink, ["link"]) ==
            doctree.transform($tree, tkLink));
    }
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
        "doctree: markdown.write: onLoss must be \"drop\" or \"refuse\", got \"\"");
}

func twWriteLossy(o as WriteOptions) {
    write(twKind("line_block", [twKind("line", [twText("x")])]), $o);
}

func twWriteBare(t as doctree.Node) {
    write($t);
}

# write's options are an optional last argument: left out, they are the
# struct made without fields (`WriteOptions{}`).
func testWriteOptionsOptional() {
    def none as WriteOptions;
    def t as doctree.Node init parse("# T\n\nSome *text* and **more**.\n\n- a\n- b\n");
    testing.assertEqual(write($t), write($t, $none));
    testing.assertThrowsArgs(
        "twWriteBare",
        [twKind("line_block", [twKind("line", [twText("x")])])],
        "doctree");
}

# --- writing in linear time (M32.9) ---

# twTextRef is mwText as it was before M32.9, one character at a time: the
# reference the regex pass must match byte for byte.
func twTextRef(s as string, ctx as MwCtx) as string {
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def out as list of string init [];
    for (def k in 0..$n) {
        def c as string init $cs[$k];
        def before as string init "";
        def after as string init "";
        if ($k > 0) {
            $before = $cs[$k - 1];
        }
        if ($k + 1 < $n) {
            $after = $cs[$k + 1];
        }
        match ($c) {
            when "\\", "`", "*", "[", "]", "<", "&", "~", "^" { $out[] = "\\" + $c; }
            when "_" {
                if (mwIsAlnum($before) and mwIsAlnum($after)) {
                    $out[] = $c;
                } else {
                    $out[] = "\\_";
                }
            }
            when "=" {
                if ($before == "=" or $after == "=" or $k == 0 or $k == $n - 1) {
                    $out[] = "\\=";
                } else {
                    $out[] = $c;
                }
            }
            when "!" {
                if ($k == $n - 1) {
                    $out[] = "\\!";
                } else {
                    $out[] = $c;
                }
            }
            when "$" {
                if ($ctx.math or $ctx.myst) {
                    $out[] = "\\$";
                } else {
                    $out[] = $c;
                }
            }
            when '{' {
                if ($ctx.heading) {
                    $out[] = "&#123;";
                } else {
                    $out[] = '\{';
                }
            }
            when '}' {
                if ($ctx.heading) {
                    $out[] = "&#125;";
                } else {
                    $out[] = $c;
                }
            }
            when "#" {
                if ($ctx.heading) {
                    $out[] = "\\#";
                } else {
                    $out[] = $c;
                }
            }
            when "\n", "\r", "\uE000" { $out[] = mwEntity($c); }
            when " " {
                if ($k > 0 and $k + 1 < $n and not mwIsSpace($before) and not mwIsSpace($after)) {
                    $out[] = MW_BREAK;
                } else {
                    $out[] = $c;
                }
            }
            else { $out[] = $c; }
        }
    }
    return strings.join($out, "");
}

# mwText writes what the character walk wrote: every string of up to three
# characters from the escapable ones, white space, U+E000 and letters, in
# running text and in a heading with maths, and long texts whose chunks
# (MW_TEXT_CHUNK) split a neighbour rule.
func testWriteTextMatchesCharWalk() {
    def abc as list of string init strings.chars('\`*[]<&~^_=!${}#' + " a\u00e9\u00a0\n\r\uE000");
    def plain as MwCtx;
    def head as MwCtx;
    $head.heading = true;
    $head.math = true;
    def texts as list of string init [""];
    for (def a in $abc) {
        $texts[] = $a;
        for (def b in $abc) {
            $texts[] = $a + $b;
            for (def c in $abc) {
                $texts[] = $a + $b + $c;
            }
        }
    }
    for (def mid in ["a_b", "x y", "=a=", "a!", " a ", "\uE000 \uE000", "==", "_ _"]) {
        for (def shift in 0..3) {
            $texts[] = strings.replicate("a", MW_TEXT_CHUNK - $shift) + $mid +
                strings.replicate("b c ", 5) + "!";
        }
    }
    $texts[] = strings.replicate("a_b c=d! \uE000 *x* ", 3000) + "=";
    def bad as list of string init [];
    for (def s in $texts) {
        for (def ctx in [$plain, $head]) {
            if (mwText($s, $ctx) != twTextRef($s, $ctx) and len($bad) < 5) {
                $bad[] = $s[..10];
            }
        }
    }
    testing.assertEqual($bad, []);
}

# twWriteMillis is the time `write` takes for a tree, in milliseconds.
func twWriteMillis(t as doctree.Node) as int {
    def t0 as time.Time init time.now();
    write($t, twDefault());
    return time.milliseconds(time.sub(time.now(), $t0));
}

# twLongPara is a paragraph of `n` runs of text holding every character the
# writer escapes, between emphasis, strong, code and link nodes.
func twLongPara(n as int) as doctree.Node {
    def link as doctree.Node init twKind("link", [twText("l_1")]);
    $link.url = "https://x.dev/a_b";
    def kids as list of doctree.Node init [];
    for (def k in 0..$n) {
        $kids[] = twText(
            'all \ ` * [ ] < & ~ ^ _ x_y = a==b c=d ! $ { } # ' + "line\nend\r\uE000 and ");
        $kids[] = twKind("emphasis", [twText("em")]);
        $kids[] = twText(" ");
        $kids[] = twKind("strong", [twText("st!")]);
        $kids[] = twText(" ");
        def code as doctree.Node init twKind("codespan", []);
        $code.text = "c`d";
        $kids[] = $code;
        $kids[] = twText(" ");
        $kids[] = $link;
        $kids[] = twText(" ok! ");
    }
    return doctree.normalize(twPara($kids));
}

# A paragraph is written in time linear in its length: a run passed whole to
# the writer of each inline node was copied at every node (400 sentences took
# 16 s). The paragraph of 800 runs is 64 KiB of text. Timing is noisy on a
# loaded machine: up to three attempts, one within the bound passes; a
# quadratic cost fails all three.
func testWriteLongParagraphLinearTime() {
    def small as doctree.Node init twLongPara(100);
    def big as doctree.Node init twLongPara(800);
    testing.assertTrue(len(doctree.textOf($big)) > 65536);
    def tries as list of string init [];
    while (len($tries) < 3) {
        def a as int init twWriteMillis($small);
        def b as int init twWriteMillis($big);
        if ($b < 16 * $a + 500) {
            break;
        }
        $tries[] = "100 in {$a} ms, 800 in {$b} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
}

# --- validation fixes (M32.11 follow-up) ---

# Item shapes the reader builds write back as themselves: two lists in one
# item (the second takes the other marker), empty items nested on one line
# (never `- - -`, a thematic break), inline text after a sublist ending in an
# empty item.
func testWriteItemShapes() {
    def cases as map of string to string init {
        "- + a\n  - b\n": "- - a\n  * b\n",
        "- + \n  - b\n": "- -\n  * b\n",
        "- + -\n": "- * -\n",
        "- + -\n  - a\n": "- * -\n  - a\n",
        "- + - +\n": "- - * -\n",
        "- +\n  x\n": "- -\n  x\n",
        "- # h\n  x\n": "- # h\n  x\n"
    };
    for (def src in $cases) {
        def t as doctree.Node init twTree($src, false, false);
        def out as string init write($t, twDefault());
        testing.assertEqual("{$src} -> {$out}", "{$src} -> " + $cases[$src]);
        testing.assertEqual(twTree($out, false, false), $t);
    }
    # Text after a sublist that would take it in lazily stays a named refusal.
    def t as doctree.Node init twTree("- a\n", false, false);
    $t.children[0].children[0].children = [
        twKind("list", [twKind("item", [twText("b")])]),
        twText("x")
    ];
    testing.assertEqual(
        twRefusal($t),
        "markdown.write: /root/children/0/children/0/children/1: this item's inline content " +
            "cannot be written (onLoss \"refuse\")");
}

# A loss in a tight item's inline content names that content, so "drop"
# leaves it out.
func testWriteDropInTightItem() {
    def t as doctree.Node init twTree("- a\n", false, false);
    $t.children[0].children[0].children = [twText("a "), twLink("u", [twLink("v", [twText("x")])])];
    def drop as WriteOptions init twDefault();
    $drop.onLoss = "drop";
    testing.assertEqual(write($t, $drop), "- a&#32;\n");
}

func twLink(url as string, kids as list of doctree.Node) as doctree.Node {
    def n as doctree.Node init twKind("link", $kids);
    $n.url = $url;
    return $n;
}

# --- caps, linear scans and strict reading ---------------------------

func htmlOf(d as doctree.Node) as string {
    return doctree.renderHtml($d);
}

func dropping() as WriteOptions {
    def o as WriteOptions;
    $o.onLoss = "drop";
    return $o;
}

# parseKind is the kind of the error parsing `src` throws, or "ok".
func parseKind(src as string, maxNodes as int) as string {
    try {
        parse($src, ParseOptions{math: false, frontMatter: false, maxNodes: $maxNodes});
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

func testMaxNodesLowersTheBudget() {
    testing.assertEqual(parseKind("a\n\nb\n", 0), "ok");
    testing.assertEqual(parseKind("a\n\nb\n", 5), "ok");
    testing.assertEqual(parseKind("a\n\nb\n", 4), "limit");
    testing.assertEqual(parseKind("*a* *b*", 3), "limit");
    testing.assertEqual(parseKind("a", -1), "markdown");
    testing.assertEqual(parseKind("a", MAX_DOC_NODES + 1), "markdown");
}

# A table's padded cells count before they are built, header row included.
func testTableCellsCountBeforeTheyAreBuilt() {
    def st as BP init blockParse("a", false, MAX_DOC_NODES - 100);
    testing.assertEqual($st.nodes, MAX_DOC_NODES - 98);
    def wide as string init strings.replicate("|a", 40) + "\n" + strings.replicate("|-", 40) + "\n";
    testing.assertEqual(parseKind($wide + strings.replicate("a\n", 2), 400), "ok");
    testing.assertEqual(parseKind($wide + strings.replicate("a\n", 8), 300), "limit");
    testing.assertEqual(
        parseKind(
            strings.replicate("|a", 3000) + "\n" + strings.replicate("|-", 3000) + "\n" +
                strings.replicate("a\n", 3000),
            0),
        "limit");
}

# A reference link copies its definition: 64 characters count as a node.
func testReferenceCopiesCount() {
    def src as string init "[a]: /" + strings.replicate("x", 6399) + "\n\n" +
        strings.replicate("[a] ", 10);
    testing.assertEqual(parseKind($src, 2000), "ok");
    testing.assertEqual(parseKind($src, 900), "limit");
}

# Escapes, entities and soft breaks stay in one text token; each paragraph's
# tokens are capped.
func testInlineTokensStayFew() {
    def got as Inlines init parseInline(strings.replicate("\\*&amp;\n", 3000), {}, 1, false, 9);
    testing.assertEqual(len($got.nodes), 1);
    testing.assertEqual(len($got.nodes[0].text), 9000);
    testing.assertEqual(
        parseKind(strings.replicate("*a ", MAX_INLINE_TOKENS // 2 + 2), 0),
        "limit");
}

# Many `<` or `[^` in one paragraph: every start is read once.
func testUnclosedMarkupIsLinear() {
    for (def u in ["<a", "<a b='", "<a b=\"", "<!--", "<?", "<![CDATA[", "<a b c ", "[^a b "]) {
        def src as string init strings.replicate($u, 8000) + "> ]";
        testing.assertEqual(len(doctree.text(parse($src))), len($src));
    }
}

func testRawTagsWithQuotedAngles() {
    for (def tag in [
        "<a b=\"x>y>z>1>2>3>4>5>6>7>8>9\">",
        "<a b='<'>",
        "<a b = 1 c d='>' />",
        "<!-- a > b -->",
        "<!-->",
        "<!--->",
        "<? a > b ?>",
        "<![CDATA[ > ]]>",
        "<!DOC a>",
        "</a  >"
    ]) {
        def d as doctree.Node init parse("x " + $tag + "y");
        testing.assertEqual($tag + " {len($d.children[0].children)}", $tag + " 3");
        testing.assertEqual($d.children[0].children[1].kind, "html_inline");
        testing.assertEqual($d.children[0].children[1].text, $tag);
    }
    for (def bad in ["<a b=\">", "<a =b>", "<a b=c\"d>", "</a b>", "<1>", "<a\"b\">", "<!-- a >"]) {
        def d as doctree.Node init parse("x " + $bad);
        testing.assertEqual(len($d.children[0].children), 1);
        testing.assertEqual(doctree.text($d), "x " + $bad);
    }
}

func testFootnoteAfterBangAndBrackets() {
    def d as doctree.Node init parse("Great![^1] and [text][^1]\n\n[^1]: note\n");
    def k as list of doctree.Node init $d.children[0].children;
    testing.assertEqual($k[0].text, "Great!");
    testing.assertEqual($k[1].kind, "footnote_ref");
    testing.assertEqual($k[2].text, " and [text]");
    testing.assertEqual($k[3].kind, "footnote_ref");
    # With a destination it is an image, as before.
    $d = parse("![^1](u)\n\n[^1]: note\n");
    testing.assertEqual($d.children[0].children[0].kind, "image");
    testing.assertEqual($d.children[0].children[0].url, "u");
}

func testInlineMathOnly() {
    def d as doctree.Node init parse(
        "$$\nx\n$$\n\n$a$",
        ParseOptions{math: true, frontMatter: false, inlineMath: true});
    testing.assertEqual($d.children[0].kind, "paragraph");
    testing.assertEqual($d.children[1].children[0].kind, "math_inline");
    $d = parse("$a$", ParseOptions{math: false, frontMatter: false, inlineMath: true});
    testing.assertEqual($d.children[0].children[0].kind, "text");
}

func testCommonMarkWhiteSpaceAndEntities() {
    # Only spaces and tabs make a line blank or are trimmed.
    testing.assertEqual(htmlOf(parse("a\n\u00A0\nb")), "<p>a \u00A0 b</p>");
    testing.assertEqual(htmlOf(parse("\u00A0a")), "<p>\u00A0a</p>");
    testing.assertEqual(htmlOf(parse("# \u00A0a")), "<h1>\u00A0a</h1>");
    # A byte order mark is no text.
    testing.assertEqual(htmlOf(parse("\uFEFF# a")), "<h1>a</h1>");
    # A numeric reference is digits only.
    testing.assertEqual(parse("[a](x&#+35;)").children[0].children[0].url, "x&#+35;");
    testing.assertEqual(parse("[a](x&#35;)").children[0].children[0].url, "x#");
    # Any character of a destination with an escape is kept.
    testing.assertEqual(parse("[a](\\*\uE000)").children[0].children[0].url, "*\uE000");
    testing.assertEqual(parse("[a](\\&amp;)").children[0].children[0].url, "&amp;");
    # A fence's language ends at a tab too.
    testing.assertEqual(parse("```a\tb\nx\n```").children[0].lang, "a");
    # An escaped brace opens no attribute list.
    testing.assertEqual(htmlOf(parse('# H \{a=b}')), '<h1>H {a=b}</h1>');
    testing.assertEqual(htmlOf(parse('# H \\{#b}')), '<h1 id="b">H \</h1>');
    # An escaped pipe at a row's end is the last cell's text.
    testing.assertEqual(splitCells('| a | b \|'), ["a", "b |"]);
}

func testHelpersReadBack() {
    testing.assertEqual(htmlOf(parse(header("h1", "Learn C #"))), "<h1>Learn C #</h1>");
    testing.assertEqual(htmlOf(parse(header("h2", "# ## "))), "<h2># ##</h2>");
    testing.assertEqual(htmlOf(parse(header("h1", "a\r\nb\rc\nd"))), "<h1>a b c d</h1>");
    testing.assertEqual(header("h1", "C# and F#"), "# C# and F#");
    def url as string init "http://h/?a=1&copy;=2&b=3&#35;";
    testing.assertEqual(parse(link("t", $url)).children[0].children[0].url, $url);
    testing.assertEqual(link("t", "/?a=1&b=2"), "[t](</?a=1&b=2>)");
    def t as doctree.Node init parse(table(["a", "b"], [], [["x\r\ny\rz\nw", "1"]]));
    testing.assertEqual(len($t.children[0].children), 2);
    testing.assertEqual(doctree.text($t.children[0].children[1].children[0]), "x y z w");
}

func testTablePrettyKeepsTheRest() {
    # Extra cells stay, a fence is left alone, a nested table keeps its place.
    testing.assertEqual(
        tablePretty("|a|b|\n|-|-|\n|1|2|extra|\nlazy"),
        "| a   | b   |\n| --- | --- |\n| 1   | 2   | extra |\nlazy");
    def code as string init "```\n|a|b|\n|-|-|\n```\n\n    |a|\n    |-|\n";
    testing.assertEqual(tablePretty($code), $code);
    testing.assertEqual(
        tablePretty("- x\n\n  |a|b|\n  |-|-|\n  |1|2|\n"),
        "- x\n\n  | a   | b   |\n  | --- | --- |\n  | 1   | 2   |\n");
    testing.assertEqual(
        tablePretty("> - |a|\n>   |-:|\n>   |1|\n"),
        "> - |   a |\n>   | --: |\n>   |   1 |\n");
    testing.assertEqual(
        tablePretty("\uFEFF|a|\r\n|-|\r\n|1|\r\nx\r\n"),
        "\uFEFF| a   |\r\n| --- |\r\n| 1   |\r\nx\r\n");
    testing.assertEqual(
        tablePretty("x[^n]\n\n[^n]: |a|\n    |-|\n"),
        "x[^n]\n\n[^n]: | a   |\n    | --- |\n");
}

# Blocks of a tight list item that would run together get a blank line.
func testWriteItemOfBlocks() {
    for (def src in [
        "- > a\n\n  > b\n",
        "- | a |\n  | --- |\n\n  | b |\n  | --- |\n",
        "- <div>\n  </div>\n\n  # h\n",
        "- t\n  : d\n\n  text\n",
        "- - a\n\n  | b |\n  | --- |\n",
        "- <!-- c -->\n  # h\n- x\n"
    ]) {
        def d as doctree.Node init parse($src);
        testing.assertEqual(htmlOf(parse(write($d))), htmlOf($d));
    }
    def tight as doctree.Node init parse("- t\n  : d\n  text\n");
    testing.assertEqual(write($tight), "- t\n  : d\n  text\n");
}

func orderedFrom(start as string) as doctree.Node {
    def d as doctree.Node init parse("1. a\n2. b\n");
    $d.children[0].attrs = {"start": $start};
    return $d;
}

func writeFromWord() {
    write(orderedFrom("x"));
}

func writePastTheLastNumber() {
    write(orderedFrom("999999999"));
}

func testWriteListStart() {
    testing.assertThrows("writeFromWord", "doctree");
    testing.assertThrows("writePastTheLastNumber", "doctree");
    testing.assertEqual(write(orderedFrom("999999998")), "999999998. a\n999999999. b\n");
    testing.assertEqual(write(orderedFrom("x"), dropping()), "1. a\n2. b\n");
}

# Losses in many blocks are all left out, those of nested blocks too.
func testWriteDropsManyLosses() {
    def bad as doctree.Node init parse("x ~q~ y\n");
    $bad.children[0].children[1].children[0].text = "a b";
    def lst as doctree.Node init parse("- z\n\n  z\n");
    $lst.children[0].children[0].children[1] = $bad.children[0];
    def d as doctree.Node init nodeOf("document");
    def want as list of string init [];
    for (def k in 0..60) {
        $d.children[] = $bad.children[0];
        $want[] = "x  y\n";
    }
    $d.children[] = $lst.children[0];
    $want[] = "- z\n\n  x  y\n";
    def got as string init write($d, dropping());
    testing.assertEqual(
        htmlOf(parse($got)),
        htmlOf(parse(regex.replace("  y", strings.join($want, "\n"), "&#32; y"))));
}

func testWriteLeadingByteOrderMark() {
    def d as doctree.Node init parse("&#65279;a\n");
    testing.assertEqual(doctree.text($d), "\uFEFFa");
    testing.assertEqual(write($d), "&#65279;a\n");
}

# A wrapped line of `=` alone would underline the line before it.
func testWriteWrapKeepsEqualsSigns() {
    def o as WriteOptions init twDefault();
    $o.width = 4;
    testing.assertEqual(write(parse("aaaa = bbbb\n"), $o), "aaaa\n&#61;\nbbbb\n");
}

# A cell's block is a loss of its own: the cell and its row stay.
func testWriteDropKeepsTheRow() {
    def o as WriteOptions init twDefault();
    def l as doctree.Node init twKind("list", [twKind("item", [twText("x")])]);
    def t as doctree.Node init twKind(
        "table",
        [
            twKind("row", [twKind("cell", [twText("h")]), twKind("cell", [twText("i")])]),
            twKind("row", [twKind("cell", [$l]), twKind("cell", [twText("v")])])
        ]);
    testing.assertTrue(strings.contains(
        twRefusal($t),
        "/root/children/1/children/0/children/0: a markdown table cell holds inline"));
    $o.onLoss = "drop";
    testing.assertEqual(write($t, $o), "| h | i |\n| --- | --- |\n|  | v |\n");
}

# Lines shaped like a table's delimiter row under a paragraph stay linear.
func testDelimiterLinesLinearTime() {
    def t0 as time.Time init time.now();
    def doc as doctree.Node init parse("a\n" + strings.replicate(":-\n", 15000));
    testing.assertEqual(len($doc.children), 1);
    testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(8000));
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
