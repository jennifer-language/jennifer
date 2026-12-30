# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# html_test.j - white-box tests for html.j. Run with:
#
#     jennifer test modules/html_test.j
#
# The overlay splices html.j in front of this file, so the tests reach
# its private helpers (escapeAttr, isVoid, renderAttrs) and the private VOID
# table by bare identifier, alongside its exported surface.
use testing;
use meta;

func testEscapeText() {
    testing.assertEqual(escape("a < b & c > d"), "a &lt; b &amp; c &gt; d");
    testing.assertEqual(escape("&amp;"), "&amp;amp;"); # & escaped first, no re-escape
    testing.assertEqual(escape("plain"), "plain");
}

# SECURITY: the public escaper is safe inside a quoted attribute value, so a
# hand-built attribute cannot be broken out of (a reflected-XSS vector).
func testEscapeQuotes() {
    testing.assertEqual(escape("a\"b'c"), "a&quot;b&#39;c");
    def q as string init "\" autofocus onfocus=alert(1) x=\"";
    testing.assertEqual(
        '<input value="' + escape($q) + '">',
        '<input value="&quot; autofocus onfocus=alert(1) x=&quot;">');
    testing.assertEqual(unescape(escape("<a href='x'>\"&\"</a>")), "<a href='x'>\"&\"</a>");
}

# Text nodes keep quotes readable: only & < > are escaped in text context.
func testTextNodeKeepsQuotes() {
    testing.assertEqual(render(text("say \"hi\" 'x'")), "say \"hi\" 'x'");
    testing.assertEqual(escapeText("a\"<"), "a\"&lt;");
}

func testTextNodeEscapes() {
    testing.assertEqual(render(text("x & <y>")), "x &amp; &lt;y&gt;");
}

func testRawIsVerbatim() {
    testing.assertEqual(render(raw("<b>bold</b> & co")), "<b>bold</b> & co");
}

func testElementBasic() {
    def kids as list of Node init [];
    $kids[] = text("hi");
    testing.assertEqual(render(element("p", [], $kids)), "<p>hi</p>");
    testing.assertEqual(render(element("br", [], [])), "<br>"); # void
}

func testAttributes() {
    def attrs as list of Attr init [];
    $attrs[] = attr("class", "box");
    $attrs[] = attr("title", "a \"b\" <c>");
    def out as string init render(element("div", $attrs, []));
    testing.assertEqual($out, "<div class=\"box\" title=\"a &quot;b&quot; &lt;c&gt;\"></div>");
}

func testBoolAttrBareName() {
    def attrs as list of Attr init [];
    $attrs[] = boolAttr("disabled");
    testing.assertEqual(render(element("input", $attrs, [])), "<input disabled>");
    # The Attr carries the boolean flag and no value.
    testing.assertTrue(boolAttr("checked").boolean);
    testing.assertEqual(boolAttr("checked").value, "");
    # A normal attribute is unaffected and still renders name="value".
    testing.assertFalse(attr("id", "x").boolean);
    testing.assertEqual(renderAttrs([attr("id", "x")], false), " id=\"x\"");
}

func testBoolAttrMixed() {
    # A boolean and a normal attribute on one element render side by side.
    def attrs as list of Attr init [];
    $attrs[] = attr("type", "checkbox");
    $attrs[] = boolAttr("checked");
    $attrs[] = boolAttr("required");
    $attrs[] = attr("name", "agree");
    testing.assertEqual(
        render(element("input", $attrs, [])),
        "<input type=\"checkbox\" checked required name=\"agree\">");
}

func injectBoolAttrName() {
    boolAttr("x onclick=alert(1)");
}
func testBoolAttrNameValidated() {
    # An invalid boolean-attribute name still throws, like attr.
    testing.assertThrows("injectBoolAttrName", "html");
    testing.assertEqual(boolAttr("data-x2").name, "data-x2");
}

func testNestedTree() {
    def a as list of Node init [];
    $a[] = text("one");
    def b as list of Node init [];
    $b[] = text("two");
    def items as list of Node init [];
    $items[] = element("li", [], $a);
    $items[] = element("li", [], $b);
    testing.assertEqual(render(element("ul", [], $items)), "<ul><li>one</li><li>two</li></ul>");
}

func testVoidDropsChildren() {
    # A void element renders no closing tag and ignores any children given.
    def kids as list of Node init [];
    $kids[] = text("ignored");
    def attrs as list of Attr init [];
    $attrs[] = attr("src", "a.png");
    testing.assertEqual(render(element("img", $attrs, $kids)), "<img src=\"a.png\">");
}

func testRenderAllFragment() {
    def frag as list of Node init [];
    $frag[] = raw("<!-- c -->");
    $frag[] = text("x>y");
    $frag[] = element("b", [], []);
    testing.assertEqual(renderAll($frag), "<!-- c -->x&gt;y<b></b>");
    testing.assertEqual(renderAll([]), "");
}

# White-box: private helpers reached by bare identifier.
func testPrivateEscapeAttr() {
    testing.assertEqual(escapeAttr("a\"b<c>&d"), "a&quot;b&lt;c&gt;&amp;d");
}

func testPrivateIsVoid() {
    testing.assertTrue(isVoid("br"));
    testing.assertTrue(isVoid("IMG")); # case-insensitive
    testing.assertTrue(isVoid("hr"));
    testing.assertFalse(isVoid("div"));
    testing.assertFalse(isVoid("span"));
}

func testPrivateRenderAttrs() {
    def attrs as list of Attr init [];
    $attrs[] = attr("id", "main");
    $attrs[] = attr("data", "x&y");
    testing.assertEqual(renderAttrs($attrs, false), " id=\"main\" data=\"x&amp;y\"");
    testing.assertEqual(renderAttrs([], false), "");
    # Under xhtml a boolean attribute expands to name="name"; a normal attribute
    # is unchanged.
    def b as list of Attr init [attr("id", "main"), boolAttr("disabled")];
    testing.assertEqual(renderAttrs($b, false), " id=\"main\" disabled");
    testing.assertEqual(renderAttrs($b, true), " id=\"main\" disabled=\"disabled\"");
}

# XHTML rendering (for EPUB / XML content documents): void elements self-close and
# boolean attributes expand, while HTML5 render is unchanged.
func testRenderXhtml() {
    testing.assertEqual(render(element("hr", [], [])), "<hr>");
    testing.assertEqual(renderXhtml(element("hr", [], [])), "<hr />");
    def inp as Node init element("input", [attr("name", "x"), boolAttr("disabled")], []);
    testing.assertEqual(render($inp), "<input name=\"x\" disabled>");
    testing.assertEqual(renderXhtml($inp), "<input name=\"x\" disabled=\"disabled\" />");
    # A non-void element and its escaping are identical in both modes.
    def p as Node init element("p", [], [text("a & b")]);
    testing.assertEqual(render($p), "<p>a &amp; b</p>");
    testing.assertEqual(renderXhtml($p), "<p>a &amp; b</p>");
    # renderAllXhtml over a fragment.
    testing.assertEqual(
        renderAllXhtml([element("br", [], []), element("hr", [], [])]),
        "<br /><hr />");
}

# --- tag / attribute name validation + safeUrl -----------------------

func injectAttrName() {
    attr("x onclick=alert(1)", "y");
}
func injectTagName() {
    element("a href=x", [], []);
}
func injectTagSpace() {
    element("bad tag", [], []);
}
func testNameInjectionBlocked() {
    testing.assertThrows("injectAttrName", "html");
    testing.assertThrows("injectTagName", "html");
    testing.assertThrows("injectTagSpace", "html");
    # Legal names still build: letters, a digit, a hyphen.
    testing.assertEqual(attr("data-x2", "v").name, "data-x2");
    testing.assertEqual(element("h1", [], []).tag, "h1");
}

func testSafeUrl() {
    testing.assertEqual(safeUrl("https://example.com/a"), "https://example.com/a");
    testing.assertEqual(safeUrl("http://x"), "http://x");
    testing.assertEqual(safeUrl("mailto:a@b.c"), "mailto:a@b.c");
    testing.assertEqual(safeUrl("/relative/path"), "/relative/path");
    testing.assertEqual(safeUrl("page.html"), "page.html");
    # Dangerous schemes fold to "#", including ones hidden behind whitespace.
    testing.assertEqual(safeUrl("javascript:alert(1)"), "#");
    testing.assertEqual(safeUrl("java\tscript:alert(1)"), "#");
    testing.assertEqual(safeUrl("  javascript:alert(1)"), "#");
    testing.assertEqual(safeUrl("data:text/html,<script>"), "#");
    # A non-ASCII (multibyte) URL must not error - rune-indexed, returned unchanged
    # for an allowed/relative reference.
    testing.assertEqual(safeUrl("http://exämple.com/x"), "http://exämple.com/x");
    testing.assertEqual(safeUrl("/café/menü"), "/café/menü");
}

# --- parser (reader) ---

func testParseBasic() {
    def doc as Node init parse("<ul class=fruit><li>apples</li><li>figs</li></ul>");
    def ul as Node init get($doc, "ul");
    testing.assertEqual($ul.tag, "ul");
    testing.assertEqual(attrOf($ul, "class"), "fruit");
    def items as list of Node init findAll($doc, "ul/li");
    testing.assertEqual(len($items), 2);
    testing.assertEqual($items[0].children[0].text, "apples");
    testing.assertEqual($items[1].children[0].text, "figs");
}

func testParseSelectors() {
    def doc as Node init parse("<div><p>a</p><p>b</p><p>c</p></div>");
    testing.assertTrue(has($doc, "div/p"));
    testing.assertEqual(len(findAll($doc, "div/p")), 3);
    testing.assertEqual(len(findAll($doc, "div/*")), 3);
    testing.assertEqual(get($doc, "div/p[2]").children[0].text, "b");
    testing.assertFalse(has($doc, "div/span"));
    testing.assertEqual(get($doc, "div/span").tag, ""); # no match -> empty node
}

func testParseAttrs() {
    def doc as Node init parse('<a href="/x" data-id=42 disabled>hi</a>');
    def a as Node init get($doc, "a");
    testing.assertEqual(attrOf($a, "href"), "/x");
    testing.assertEqual(attrOf($a, "data-id"), "42"); # unquoted value
    testing.assertTrue(hasAttr($a, "disabled")); # boolean attribute
    testing.assertFalse(hasAttr($a, "nope"));
    testing.assertEqual(attrOf($a, "nope"), "");
}

func testParseRoundTrip() {
    def src as string init "<p>Hello <a href=\"/x\">link</a> &amp; more</p>";
    testing.assertEqual(render(get(parse($src), "p")), $src);
}

func testParseTolerant() {
    # void elements, unquoted attr, comment skipped, mismatched </i> ignored + <b> auto-closed
    def doc as Node init parse("<div><br><img src=a.png><!-- c --><b>x</i></div>");
    testing.assertEqual(render(get($doc, "div")), "<div><br><img src=\"a.png\"><b>x</b></div>");
}

func testParseScriptRaw() {
    def doc as Node init parse("<script>if (a < b) x();</script>");
    testing.assertEqual(get($doc, "script").children[0].text, "if (a < b) x();");
}

func testParseDoctype() {
    def doc as Node init parse("<!DOCTYPE html><html><body>hi</body></html>");
    testing.assertTrue(has($doc, "html/body"));
    testing.assertEqual(get($doc, "html/body").children[0].text, "hi");
}

# many sibling nodes under one parent must not make parse()
# O(N^2) - html.parse is a tolerant reader for untrusted documents. The flat
# sibling buffer makes each append O(1), so this large document (tens of seconds
# with a per-append subtree copy) parses promptly and correctly. Reaching
# the assertions at all is the non-quadratic signal.
func testManySiblingsLinear() {
    def doc as string init strings.replicate("<p class=\"x\">hi <b>w</b></p>", 4000);
    def t as Node init parse($doc);
    testing.assertEqual(len($t.children), 4000);
    testing.assertEqual(render($t.children[0]), "<p class=\"x\">hi <b>w</b></p>");
    testing.assertEqual(render($t.children[3999]), "<p class=\"x\">hi <b>w</b></p>");
}

# The flat-buffer rewrite preserves tolerant mismatched-nesting folding: an end
# tag closes every open element above its match, and the stray content becomes a
# following sibling.
func testMismatchedNestingFold() {
    testing.assertEqual(render(parse("<b><i>x</b>y").children[0]), "<b><i>x</i></b>");
    testing.assertEqual(parse("<b><i>x</b>y").children[1].text, "y");
}

# a raw-text element (script / style) closes on its end tag
# regardless of case, so </SCRIPT> ends a <script> (the start tag is normalised to
# lowercase) and the rest of the document is parsed rather than swallowed into the
# raw body.
func testRawTextCaseInsensitiveClose() {
    def t as Node init parse("<SCRIPT>var a=1;</SCRIPT><p>after</p>");
    testing.assertEqual(len($t.children), 2);
    testing.assertEqual(render($t.children[0]), "<script>var a=1;</script>");
    testing.assertEqual(render($t.children[1]), "<p>after</p>");
}

# scanning a long raw-text body (script / style) or a long
# comment splits the terminator literal once per scan, not once per scanned
# character (no per-character list allocation). Trees stay identical: a
# long script body is preserved verbatim and closed by a case-insensitive end tag,
# and the element after it survives; a long comment is skipped.
func testRawTextAndCommentLongBodyScan() {
    def body as string init strings.replicate("a < b & c; ", 500);
    def doc as Node init parse("<SCRIPT>" + $body + "</SCRIPT><p>after</p>");
    testing.assertEqual(len($doc.children), 2);
    testing.assertEqual($doc.children[0].tag, "script");
    testing.assertTrue(strings.contains(render($doc.children[0]), "a < b & c;"));
    testing.assertEqual(render($doc.children[1]), "<p>after</p>");
    def doc2 as Node init parse("<!--" + strings.replicate("x", 4000) + "--><p>z</p>");
    testing.assertEqual(len($doc2.children), 1);
    testing.assertEqual(render($doc2.children[0]), "<p>z</p>");
}

# quickStartTag (native regex) must agree with readStartTag (rune walk) on every
# tag it answers, and hand back i = -1 for the shapes only the walk reads right.
func testQuickStartTagMatchesScanner() {
    def segs as list of string init [
        "a",
        "a href=\"x\"",
        "a href='x' class=y",
        "br/",
        "img src=/a/b.png alt=\"\" /",
        "input disabled",
        "input  disabled  value = \"v\" ",
        "a x=",
        "a x= y",
        "a X=\"&amp;\" y='&lt;'",
        "a / b",
        "a x=b\"c",
        "A HREF=X",
        "a\n\tx=\"1\"\r\ny=2",
        "a x=\"\" y=''",
        "div data-x=\"a=b\" data-y='\"'"
    ];
    for (def seg in $segs) {
        def slow as ScanTag init readStartTag($seg + ">", 0, len($seg) + 1);
        def quick as ScanTag init quickStartTag($seg, len($seg) + 1);
        testing.assertEqual($quick, $slow);
    }
    for (def odd in ["a b\"c x=\"y", "a x=\"open", "a 'q'", "a x='y\"z"]) {
        testing.assertEqual(quickStartTag($odd, 0).i, -1);
    }
    # A quoted value holding ">" falls back and still parses whole.
    def doc as Node init parse("<a title=\"1 > 0\" b\"c x=\"y>z\">t</a>");
    testing.assertEqual(attrOf($doc.children[0], "title"), "1 > 0");
    testing.assertEqual(attrOf($doc.children[0], "x"), "y>z");
}

# A Node / Attr built as a struct literal skips the constructors' name check;
# render still refuses a name that would break out of the tag.
func renderForgedAttr() {
    def a as Attr init Attr{name: "x onclick=alert(1)", value: "", boolean: true};
    def n as Node init Node{kind: NodeKind.Element, tag: "p", attrs: [$a], children: [], text: ""};
    return render($n);
}
func renderForgedTag() {
    def n as Node init Node{
        kind: NodeKind.Element,
        tag: "p><script",
        attrs: [],
        children: [],
        text: ""
    };
    return render($n);
}
func testRenderRefusesForgedNames() {
    testing.assertThrows("renderForgedAttr", "html");
    testing.assertThrows("renderForgedTag", "html");
}

# A refused name is quoted in the message: a CR / LF in it cannot forge a log
# line, and a long one is cut.
func testRefusedNameIsQuoted() {
    try {
        render(Node{
            kind: NodeKind.Element,
            tag: "p\r\nINFO forged\u202e",
            attrs: [],
            children: [],
            text: ""
        });
        throw Error{kind: "missed", message: "a forged tag"};
    } catch (e) {
        testing.assertEqual($e.kind, "html");
        testing.assertEqual(
            $e.message,
            "html: cannot render tag name \"p\\r\\nINFO forged\\xe2\\x80\\xae\"");
    }
    try {
        attr("a\nb", "v");
        throw Error{kind: "missed", message: "a bad attribute name"};
    } catch (e) {
        testing.assertFalse(strings.contains($e.message, "\n"));
        testing.assertTrue(strings.contains($e.message, "\"a\\nb\""));
    }
    testing.assertEqual(quotedName("q\"\\"), "\"q\\\"\\\\\"");
    testing.assertEqual(
        quotedName(strings.replicate("x", 70)),
        "\"" + strings.replicate("x", 64) + "\"...");
}

# parse keeps names render accepts (Vue's @click) and drops ones that are only
# ever a parse error (a quote or `<` in the name).
func testParseAttributeNames() {
    def p as Node init parse("<button @click=\"go\" a\"b=\"1\">x</button>");
    def b as Node init get($p, "button");
    testing.assertEqual(attrOf($b, "@click"), "go");
    testing.assertEqual(len($b.attrs), 1);
    testing.assertContains(render($b), "@click=\"go\"");
}

# Non-ASCII text in every token kind, repeated past the length where positions
# resume from the interpreter's rune cursor: text runs, attribute values and
# names, comments, a quoted ">" that sends a tag to the slow reader, a stray
# "<", and a raw-text body closed by an upper-case end tag.
func testParseNonAsciiAcrossTokens() {
    def unit as string init "<p title=\"Größe\">Straße ü<b>漢字</b> 🙂</p><!-- é > ü --><br>";
    def src as string init strings.replicate($unit, 20) +
        '<a title="1 > é" é=ü>t ö</a>ß < ü<script>if (ä < ö) {}</SCRIPT><p data-x=é>end ö</p>';
    def doc as Node init parse($src);
    testing.assertEqual(len($doc.children), 46);
    def p as Node init $doc.children[38];
    testing.assertEqual($p.tag, "p");
    testing.assertEqual(attrOf($p, "title"), "Größe");
    testing.assertEqual($p.children[0].text, "Straße ü");
    testing.assertEqual($p.children[1].children[0].text, "漢字");
    testing.assertEqual($p.children[2].text, " 🙂");
    testing.assertEqual($doc.children[39].tag, "br");
    def a as Node init $doc.children[40];
    testing.assertEqual(attrOf($a, "title"), "1 > é");
    testing.assertEqual(attrOf($a, "é"), "ü");
    testing.assertEqual($a.children[0].text, "t ö");
    testing.assertEqual($doc.children[41].text, "ß ");
    testing.assertEqual($doc.children[42].text, "<");
    testing.assertEqual($doc.children[43].text, " ü");
    testing.assertEqual($doc.children[44].children[0].text, 'if (ä < ö) {}');
    testing.assertEqual(attrOf($doc.children[45], "data-x"), "é");
    testing.assertEqual(render($doc.children[45]), "<p data-x=\"é\">end ö</p>");
}

func nestedDivs(depth as int) {
    return strings.replicate("<div>", $depth) + "x" + strings.replicate("</div>", $depth);
}

func overDepthCap() {
    parse(nestedDivs(MAX_PARSE_DEPTH));
}

# The module's depth cap fires below the interpreter's 1000-level value cap
# (two levels per element): the root and 255 elements parse, one more is
# kind "limit". On jennifer-tiny the interpreter's 64-level cap fires first
# (see MAX_PARSE_DEPTH), so there the deepest tree it holds, TINY_DEPTH
# elements, parses and the over-cap document is still kind "limit".
def const TINY_DEPTH as int init 29;
func testDepthCapIsExact() {
    testing.assertEqual(MAX_PARSE_DEPTH, 256);
    def deep as int init MAX_PARSE_DEPTH - 1;
    if (meta.BUILD == "tinygo") {
        $deep = TINY_DEPTH;
    }
    def doc as Node init parse(nestedDivs($deep));
    testing.assertEqual(len($doc.children), 1);
    testing.assertThrows("overDepthCap", "limit");
}

func overNodeBudget() {
    parse(strings.replicate("<br>", MAX_PARSE_NODES + 1));
}

# A document of more than MAX_PARSE_NODES nodes is kind "limit".
func testNodeBudgetIsALimitError() {
    testing.assertEqual(MAX_PARSE_NODES, 200000);
    testing.assertThrows("overNodeBudget", "limit");
}

# render / renderXhtml of the parse root emit its children, not a <#root> tag.
func testRenderParseRoot() {
    def doc as Node init parse("<p>a<br>b</p><hr>");
    testing.assertEqual(render($doc), "<p>a<br>b</p><hr>");
    testing.assertEqual(renderXhtml($doc), "<p>a<br />b</p><hr />");
}

# Every tree parse returns renders: a tag name with a character render refuses
# keeps its place with U+FFFD there (its end tag matches it), and an attribute
# with such a name is dropped, on both the quick and the slow start-tag path.
func testParseOutputAlwaysRenders() {
    testing.assertEqual(render(parse("<p>x<b\"y>z</b\"y></p>")), "<p>x<b\uFFFDy>z</b\uFFFDy></p>");
    testing.assertEqual(render(parse("<p a\u0001b=1 c=2>t</p>")), "<p c=\"2\">t</p>");
    testing.assertEqual(render(parse("<p a\u0001b=\"1>\" c=2>t</p>")), "<p c=\"2\">t</p>");
    testing.assertEqual(render(parse("<a<b>t")), "<a\uFFFDb>t</a\uFFFDb>");
}

func selectorIndexX() {
    findAll(parse("<ul><li>a</li></ul>"), "ul/li[x]");
}
func selectorIndexZero() {
    findAll(parse("<ul><li>a</li></ul>"), "ul/li[0]");
}
func selectorIndexSpaced() {
    findAll(parse("<ul><li>a</li></ul>"), "ul/li[ 1 ]");
}
func selectorIndexUnclosed() {
    get(parse("<ul><li>a</li></ul>"), "ul/li[1");
}
func selectorIndexSigned() {
    has(parse("<ul><li>a</li></ul>"), "ul/li[+1]");
}

# A malformed selector index is an "html" error, not a match on every child;
# spaces around a whole step are still ignored.
func testSelectorIndexIsStrict() {
    def doc as Node init parse("<ul><li>a</li><li>b</li></ul>");
    testing.assertEqual(len(findAll($doc, " ul / li[2] ")), 1);
    testing.assertEqual(get($doc, "ul/li[2]").children[0].text, "b");
    testing.assertEqual(len(findAll($doc, "ul/li[3]")), 0);
    testing.assertThrows("selectorIndexX", "html");
    testing.assertThrows("selectorIndexZero", "html");
    testing.assertThrows("selectorIndexSpaced", "html");
    testing.assertThrows("selectorIndexUnclosed", "html");
    testing.assertThrows("selectorIndexSigned", "html");
}

# Tokenizer details: `<!-->` and `<!--->` are empty comments, `--!>` also ends
# one, `</>` and `</ p>` close nothing, and only `</script` followed by a
# space, `/` or `>` ends a script.
func testParseTokenizerEdges() {
    testing.assertEqual(render(parse("a<!-->b<p>c</p>")), "ab<p>c</p>");
    testing.assertEqual(render(parse("a<!--->b")), "ab");
    testing.assertEqual(render(parse("a<!-- x --!>b")), "ab");
    testing.assertEqual(render(parse("<p>x</>y</p>")), "<p>xy</p>");
    testing.assertEqual(render(parse("<p>x</ p>y</p>")), "<p>xy</p>");
    testing.assertEqual(render(parse("<b>x</b class=z>y")), "<b>x</b>y");
    def doc as Node init parse("<script>a</scripts>b</script >c");
    testing.assertEqual($doc.children[0].children[0].text, "a</scripts>b");
    testing.assertEqual($doc.children[1].text, "c");
    testing.assertEqual(parse("<script>a</script/>c").children[1].text, "c");
    testing.assertEqual(parse("<style>a</style").children[0].children[0].text, "a</style");
}

# parse decodes character references: named ones from the table (with their
# `;`), decimal and hex numeric ones (`;` optional) with the tokenizer's
# replacements; anything else stays as written. render then writes the
# characters, re-escaping only the markup ones.
func testParseDecodesCharacterReferences() {
    testing.assertEqual(parse("a&nbsp;b").children[0].text, "a\u00A0b");
    testing.assertEqual(
        render(parse("<p>&nbsp;&copy;&eacute;&mdash;</p>")),
        "<p>\u00A0\u00A9\u00E9\u2014</p>");
    testing.assertEqual(parse("&#233;&#xE9;&#XE9&#65x").children[0].text, "\u00E9\u00E9\u00E9Ax");
    testing.assertEqual(
        parse("&#0;&#xD800;&#x110000;&#150;").children[0].text,
        "\uFFFD\uFFFD\uFFFD\u2013");
    testing.assertEqual(
        parse("&amp;lt; &bogus; &nbsp &; &#; &#x;").children[0].text,
        "&lt; &bogus; &nbsp &; &#; &#x;");
    testing.assertEqual(parse("&#" + strings.replicate("0", 60) + "65;!").children[0].text, "A!");
    testing.assertEqual(
        parse("&#" + strings.replicate("9", 60) + ";!").children[0].text,
        "\uFFFD!");
    testing.assertEqual(
        attrOf(parse("<a title=\"&lt;&nbsp;&#x41;\" b=&amp;c>").children[0], "title"),
        "<\u00A0A");
    testing.assertEqual(attrOf(parse("<a b=&amp;c>").children[0], "b"), "&c");
    testing.assertEqual(
        render(parse("<p title=\"&quot;&amp;\">&lt;&amp;</p>")),
        "<p title=\"&quot;&amp;\">&lt;&amp;</p>");
}

# A `/` between attributes is white space; only one right before the `>`
# closes the tag. A form feed separates like any other space.
func testParseSlashAndFormFeed() {
    testing.assertEqual(
        render(parse('<a href="x"/class=y>in</a>')),
        '<a href="x" class="y">in</a>');
    testing.assertEqual(render(parse("<div / class='>'>in</div>")), '<div class="&gt;">in</div>');
    testing.assertEqual(render(parse("<div class='>'/>in")), '<div class="&gt;"></div>in');
    testing.assertEqual(
        render(parse("<P\u000Cclass=a\u000Cid=b>t</P>")),
        '<p class="a" id="b">t</p>');
}

# An XML prologue or processing instruction is a comment, not text.
func testParseSkipsProcessingInstruction() {
    testing.assertEqual(render(parse('<?xml version="1.0"?><p>a</p><?x')), "<p>a</p>");
}

# The first attribute of a name wins, on both tag readers.
func testParseKeepsFirstDuplicateAttribute() {
    testing.assertEqual(render(parse("<a x=1 X=2 y>q</a>")), '<a x="1" y>q</a>');
    testing.assertEqual(render(parse("<a x='>' x=2>q</a>")), '<a x="&gt;">q</a>');
}

# Either comment terminator may come first, or never come.
func testParseManyComments() {
    testing.assertEqual(render(parse("<!--a--!>b<!--c-->d<!--e--!>f<!--g")), "bdf");
    def d as Node init parse(strings.replicate("<!--a-->", 20000) + "x");
    testing.assertEqual(render($d), "x");
}

func testXhtmlIsXml() {
    testing.assertEqual(
        renderXhtml(parse('<script>a<b && c</script>')),
        "<script>a&lt;b &amp;&amp; c</script>");
    testing.assertEqual(render(parse('<script>a<b && c</script>')), "<script>a<b && c</script>");
    def cdata as string init "<style>/*<![CDATA[*/ a>b /*]]>*/</style>";
    testing.assertEqual(renderXhtml(parse($cdata)), $cdata);
    testing.assertEqual(
        renderXhtml(parse('<p title="&#2;">a&#1;&#12;b</p>')),
        "<p title=\"\uFFFD\">a\uFFFD\uFFFDb</p>");
}

func rendersDuplicate() {
    renderXhtml(element("p", [attr("a", "1"), boolAttr("a")], []));
}

func rendersBadXmlName() {
    renderXhtml(parse('<p @click="x">'));
}

func testXhtmlRefusesWhatXmlHasNot() {
    testing.assertThrows("rendersDuplicate", "html");
    testing.assertThrows("rendersBadXmlName", "html");
    testing.assertEqual(
        renderXhtml(parse('<p v-bind:x="1" :y="2">a</p>')),
        '<p v-bind:x="1" :y="2">a</p>');
}

func selectsAnyDepth() {
    findAll(parse("<ul><li>a</li></ul>"), "//li");
}

func selectsEmptyStep() {
    findAll(parse("<ul><li>a</li></ul>"), "ul//li");
}

func testSelectorSteps() {
    testing.assertThrows("selectsAnyDepth", "html");
    testing.assertThrows("selectsEmptyStep", "html");
    def d as Node init parse("<ul><li>a</li></ul>");
    testing.assertEqual(len(findAll($d, "/ul/li")), 1);
    testing.assertTrue(has(element("x", [], [element("DIV", [], [])]), "div"));
    testing.assertTrue(has(element("x", [], [element("DIV", [], [])]), "DIV"));
}

# A script / style text is written as it is only when it is one CDATA section;
# what follows the section's end would be markup in XML.
func testXhtmlCdataHoldsNoMarkup() {
    for (def ok in [
        "<style><![CDATA[a>b]]></style>",
        "<script>//<![CDATA[\nif (a < b) \{\}\n//]]>\n</script>"
    ]) {
        testing.assertEqual(renderXhtml(parse($ok)), $ok);
    }
    for (def bad in [
        "<![CDATA[x]]><img src=\"x\" onerror=\"alert(1)\"/>",
        "<![CDATA[x]]><b/><![CDATA[y]]>",
        "var a = \"<![CDATA[\"; ",
        "<![CDATA[x",
        "<i/><![CDATA[x]]>"
    ]) {
        testing.assertEqual(
            renderXhtml(parse("<style>" + $bad + "</style>")),
            "<style>" + escapeText($bad) + "</style>");
    }
}

# An end tag HTML lets a document leave out is implied by the next start tag.
func testOptionalEndTags() {
    def cases as map of string to string init {
        "<ul><li>a<li>b<li>c</ul>": "<ul><li>a</li><li>b</li><li>c</li></ul>",
        "<ul><li>a<ul><li>b<li>c</ul><li>d</ul>": "<ul><li>a<ul><li>b</li><li>c</li></ul></li><li>d</li></ul>",
        "<ul><li><div><b>a<li>c</ul>": "<ul><li><div><b>a</b></div></li><li>c</li></ul>",
        "<dl><dt>a<dd>b<dd><p>c<dt>d</dl>": "<dl><dt>a</dt><dd>b</dd><dd><p>c</p></dd><dt>d</dt></dl>",
        "<p>a<p>b<div>c</div>d": "<p>a</p><p>b</p><div>c</div>d",
        "<p>a<b>b</b><hr>c": "<p>a<b>b</b></p><hr>c",
        "<p><a><div>b</div></a>c</p>": "<p><a><div>b</div></a>c</p>",
        "<p><button><p>a</button>b": "<p><button><p>a</p></button>b</p>",
        "<table><tr><td>a<td>b<tr><th>c<th><p>d</table>": "<table><tr><td>a</td><td>b</td></tr><tr><th>c</th><th><p>d</p></th></tr></table>",
        "<table><tr><td>a<table><tr><td>b</table>c<td>d</table>": "<table><tr><td>a<table><tr><td>b</td></tr></table>c</td><td>d</td></tr></table>",
        "<table><tbody><tr><td>a</tbody></table>": "<table><tbody><tr><td>a</td></tr></tbody></table>",
        "<select><option>a<option selected>b</select>": "<select><option>a</option><option selected>b</option></select>",
        "<li>a<ol>b<li>c": "<li>a<ol>b<li>c</li></ol></li>",
        "<div>a<div>b": "<div>a<div>b</div></div>"
    };
    for (def src in maps.keys($cases)) {
        testing.assertEqual(render(parse($src)), $cases[$src]);
    }
    # More items than the nesting cap has levels.
    def items as Node init parse("<ul>" + strings.replicate("<li>item", 1000) + "</ul>");
    testing.assertEqual(len(findAll($items, "ul/li")), 1000);
}

# A wide document under a deep chain costs about what it costs at the top.
func testDeepAndWide() {
    def depth as int init 200;
    if (meta.BUILD == "tinygo") {
        $depth = 20;
    }
    def d as Node init parse(strings.replicate("<div>", $depth) + strings.replicate("<br>", 3000));
    for (def i in 0..$depth) {
        $d = $d.children[0];
    }
    testing.assertEqual(len($d.children), 3000);
}
