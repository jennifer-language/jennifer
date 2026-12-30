# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# doctree_html_test.j - tests for doctree.fromHtml (doctree_html.inc.j). Run
# with:
#
#     jennifer test modules/doctree_html_test.j
#
# Not an overlay (doctree_test.j is doctree's): it imports doctree with the
# readers, so a tree a reader built is the same doctree.Node fromHtml reads.
# The stability tests render each reader's sample documents and a hand-built
# tree of every kind to HTML, read that back and render it again: the two
# renders are equal.
use testing;
use convert;
use math;
use os;
use strings;
use time;
import "./html.j" as html;
import "./ansi.j" as ansi;
import "./doctree.j" as doctree;
import "./markdown.j" as markdown;
import "./rst.j" as rst;
import "./myst.j" as myst;

# --- helpers ---

func lenient() as doctree.HtmlReadOptions {
    def o as doctree.HtmlReadOptions;
    return $o;
}

func strictly() as doctree.HtmlReadOptions {
    def o as doctree.HtmlReadOptions;
    $o.strict = true;
    return $o;
}

# read is the lenient reading of an HTML string.
func read(src as string) as doctree.Node {
    return doctree.fromHtml(html.parse($src), lenient());
}

# readStrict is the strict reading of an HTML string.
func readStrict(src as string) as doctree.Node {
    return doctree.fromHtml(html.parse($src), strictly());
}

# toHtml renders a tree with renderHtml's defaults.
func toHtml(t as doctree.Node) as string {
    def o as doctree.HtmlOptions;
    return doctree.renderHtml($t, $o);
}

# again is the HTML `h` reads as, rendered.
func again(h as string) as string {
    return toHtml(read($h));
}

# stable checks that the HTML a tree renders to reads back as a tree that
# renders the same, as a fragment and as a standalone page.
func stable(t as doctree.Node) {
    def h as string init toHtml($t);
    testing.assertEqual(again($h), $h);
    def o as doctree.HtmlOptions;
    $o.standalone = true;
    def page as string init doctree.renderHtml($t, $o);
    testing.assertEqual(
        doctree.renderHtml(doctree.fromHtml(html.parse($page), lenient()), $o),
        $page);
}

# kinds lists the kinds of a document's blocks.
func kinds(doc as doctree.Node) as list of string {
    def out as list of string init [];
    for (def c in $doc.children) {
        $out[] = $c.kind;
    }
    return $out;
}

# first is a document's first block.
func first(src as string) as doctree.Node {
    return read($src).children[0];
}

func n(kind as string, kids as list of doctree.Node) as doctree.Node {
    def x as doctree.Node;
    $x.kind = $kind;
    $x.children = $kids;
    return $x;
}

func t(s as string) as doctree.Node {
    def x as doctree.Node;
    $x.kind = "text";
    $x.text = $s;
    return $x;
}

func withAttrs(x as doctree.Node, attrs as map of string to string) as doctree.Node {
    $x.attrs = $attrs;
    return $x;
}

# --- stability over the renderer's own output ---

func testStableMarkdown() {
    def docs as list of string init [
        "# Title \{#top\}\n\nSome *emphasis*, **strong**, `code`, ~~gone~~ and " +
            "[a](https://x.dev \"t\").\n",
        "- one\n- two\n  - nested\n\n1. a\n2. b\n\n- [x] done\n- [ ] open\n",
        "> quote\n> more\n\n```go\nfunc main() \{\}\n```\n\n---\n",
        "| a | b |\n|:--|--:|\n| 1 | 2 |\n\nText with a footnote[^1].\n\n[^1]: The note.\n",
        "One  \nline two\\\nthree ![alt](img.png \"t\") <span>x</span> &amp; *a **b** c*\n",
        "Term\n: Definition\n\n> [!NOTE]\n> An alert.\n\n> [!WARNING] Careful\n> Text.\n",
        "3. three\n4. four\n\n## Sub \{.cls data-x=\"1\"\}\n\n" +
            "[link](javascript:alert(1)) ![i](data:x)\n",
        "- a\n\n  para\n\n- b\n\n```\nplain\n\n  indented\n```\n"
    ];
    for (def src in $docs) {
        stable(markdown.parse($src));
    }
    def o as markdown.ParseOptions;
    $o.math = true;
    stable(markdown.parse("Inline $x^2$ and\n\n$$\n\\sum_i i\n$$\n", $o));
}

func testStableRst() {
    def docs as list of string init [
        "Title\n=====\n\nSome *emphasis*, **strong**, ``code`` and `a <https://x.dev>`_.\n",
        "- one\n- two\n\n  - nested\n\n#. a\n#. b\n",
        "term\n   definition\n\n.. note::\n\n   An admonition.\n\n::\n\n   literal\n",
        "Text [#]_ and [CIT]_.\n\n.. [#] A note.\n\n.. [CIT] A citation.\n",
        "| line one\n| line two\n\n.. code:: python\n\n   x = 1\n\n----\n\nEnd.\n",
        "=====  =====\nA      B\n=====  =====\n1      2\n=====  =====\n",
        ".. contents:: Index\n\nOne\n===\n\nTwo\n---\n\nThree\n=====\n",
        ".. topic:: About\n\n   Topic text.\n\n.. rubric:: A rubric\n\n" +
            "H\\ :sub:`2`\\ O and x\\ :sup:`2`.\n",
        ".. math::\n\n   e^\{i\\pi\} + 1 = 0\n\nInline :math:`a^2`.\n",
        "+---+---+\n| a | b |\n+===+===+\n| c     |\n+---+---+\n| d | e |\n+---+---+\n",
        ".. admonition:: Custom title\n\n   Body.\n\n.. warning:: Mind.\n",
        "| a\n|    indented\n|\n| b\n"
    ];
    for (def src in $docs) {
        stable(rst.parse($src));
    }
}

func testStableMyst() {
    def docs as list of string init [
        "---\ntitle: T\n---\n# Title\n\nSome *emphasis* and \{abbr\}`HTML (HyperText)`.\n",
        "```\{note\}\nAn admonition.\n```\n\n```\{code-block\} python\nx = 1\n```\n",
        "(target)=\n## Section\n\nSee \{ref\}`target` and \{math\}`x^2`.\n",
        "- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n",
        "```\{math\}\nx + y\n```\n\n```\{figure\} img.png\n:alt: A picture\n\nThe caption.\n\n" +
            "The legend.\n```\n"
    ];
    for (def src in $docs) {
        stable(myst.parse($src));
    }
}

# everyInline is a paragraph holding every inline kind.
func everyInline() as doctree.Node {
    def link as doctree.Node init n("link", [t("l")]);
    $link.url = "https://x.dev/?a=1&b=2";
    $link.title = "T";
    $link.attrs = {"rel": "nofollow", "lang": "en"};
    def img as doctree.Node init withAttrs(n("image", []), {"width": "10"});
    $img.url = "pic.png";
    $img.text = "alt";
    $img.title = "it";
    def abbr as doctree.Node init n("abbr", [t("HTML")]);
    $abbr.title = "HyperText Markup Language";
    def cs as doctree.Node init withAttrs(n("codespan", []), {"class": "k"});
    $cs.text = "x < y";
    def mi as doctree.Node init n("math_inline", []);
    $mi.text = "a^2";
    def fr as doctree.Node init withAttrs(n("footnote_ref", []), {"id": "r1"});
    $fr.text = "1";
    $fr.url = "#n1";
    def cr as doctree.Node init n("citation_ref", []);
    $cr.text = "CIT";
    $cr.url = "#c1";
    def ref as doctree.Node init n("ref", []);
    $ref.url = "#h";
    def raw as doctree.Node init n("html_inline", []);
    $raw.text = "<b>";
    def para as doctree.Node init n(
        "paragraph",
        [
            t("a "),
            n("strong", [t("s")]),
            n("emphasis", [t("e")]),
            n("strikethrough", [t("d")]),
            n("highlight", [t("m")]),
            n("subscript", [t("2")]),
            n("superscript", [t("3")]),
            n("underline", [t("u")]),
            $link,
            $img,
            n("line_break", []),
            withAttrs(n("span", [t("sp")]), {"class": "x-deck-note", "data-v": "1"}),
            withAttrs(n("cite", [t("ci")]), {"id": "ci"}),
            $abbr,
            $cs,
            $mi,
            $fr,
            $cr,
            $ref,
            $raw
        ]);
    return $para;
}

# everyKind is a hand-built document holding every kind the HTML renderer
# writes, with attributes on the kinds that keep them.
func everyKind() as doctree.Node {
    def h as doctree.Node init withAttrs(n("heading", [t("Head")]), {"id": "h", "class": "c"});
    $h.level = 2;
    def h3 as doctree.Node init n("heading", [t("Third")]);
    $h3.level = 3;
    def para as doctree.Node init everyInline();
    def code as doctree.Node init withAttrs(n("code", []), {"id": "code1"});
    $code.lang = "go";
    $code.text = "\nfunc main() \{\}\n";
    def ol as doctree.Node init n(
        "list",
        [
            n("item", [t("one")]),
            n("item", [n("paragraph", [t("two")]), n("list", [n("item", [t("deep")])])])
        ]);
    $ol.ordered = true;
    $ol.attrs = {"start": "4", "enumtype": "i"};
    def taskItem as doctree.Node init withAttrs(
        n("item", [t("done")]),
        {"task": "true", "checked": "true"});
    def openItem as doctree.Node init withAttrs(
        n("item", [t("open")]),
        {"task": "true", "checked": "false", "class": "k"});
    def dl as doctree.Node init n(
        "definition_list",
        [n("def_term", [t("term")]), n("def_desc", [n("paragraph", [t("desc")]), n("code", [])])]);
    def c1 as doctree.Node init withAttrs(n("cell", [t("A")]), {"colspan": "2"});
    def c2 as doctree.Node init n("cell", [t("B")]);
    $c2.align = "right";
    def c3 as doctree.Node init withAttrs(
        n("cell", [t("C")]),
        {"rowspan": "2", "align": "justify"});
    def table as doctree.Node init withAttrs(
        n(
            "table",
            [
                n("row", [$c1]),
                n("row", [$c2, $c3]),
                n("row", [n("cell", [n("paragraph", [t("p")])])])
            ]),
        {"headerRows": "2", "class": "wide"});
    $table.title = "Tab";
    def ad as doctree.Node init withAttrs(
        n("admonition", [n("paragraph", [t("careful")])]),
        {"class": "x"});
    $ad.lang = "warning";
    def ad2 as doctree.Node init n("admonition", [n("paragraph", [t("b")])]);
    $ad2.lang = "note";
    $ad2.title = "Heads up";
    def note as doctree.Node init withAttrs(
        n("footnote", [n("paragraph", [t("note")])]),
        {"id": "n1", "label": "1", "backref": "r1"});
    def cit as doctree.Node init withAttrs(
        n("citation", [t("cited")]),
        {"id": "c1", "label": "CIT"});
    def fimg as doctree.Node init n("image", []);
    $fimg.url = "f.png";
    $fimg.text = "f";
    def fig as doctree.Node init withAttrs(
        n(
            "figure",
            [
                $fimg,
                withAttrs(n("caption", [t("cap "), n("emphasis", [t("e")])]), {"class": "cc"}),
                n("legend", [n("paragraph", [t("leg")])])
            ]),
        {"id": "f"});
    def topic as doctree.Node init n("topic", [n("paragraph", [t("in topic")])]);
    $topic.title = "Topic";
    def math as doctree.Node init n("math", []);
    $math.text = "x + 1";
    def toc as doctree.Node init n("toc", []);
    $toc.title = "Contents";
    $toc.attrs = {"depth": "2"};
    def lb as doctree.Node init n(
        "line_block",
        [n("line", [t("one")]), n("line", []), n("line_block", [n("line", [t("in")])])]);
    def doc as doctree.Node init n(
        "document",
        [
            $toc,
            $h,
            $para,
            $code,
            $ol,
            n("list", [$taskItem, $openItem]),
            $dl,
            $table,
            withAttrs(n("quote", [n("paragraph", [t("q")])]), {"lang": "de"}),
            $ad,
            $ad2,
            n("thematic_break", []),
            $lb,
            $note,
            $cit,
            $fig,
            $topic,
            withAttrs(n("rubric", [t("rub")]), {"class": "r"}),
            withAttrs(
                n("container", [t("c"), n("paragraph", [t("in")])]),
                {"class": "x-deck-box", "data-k": "v"}),
            $math,
            $h3
        ]);
    $doc.meta.title = "Every kind";
    $doc.meta.lang = "en";
    $doc.meta.authors = ["A", "B"];
    $doc.meta.subtitle = "Sub";
    $doc.meta.date = "2026-12-10";
    $doc.meta.keywords = ["k1", "k2"];
    return $doc;
}

func testStableEveryKind() {
    stable(everyKind());
}

# The tree read back is the tree rendered where HTML holds all of it (a
# `ref` becomes the link it renders as, so it is left out).
func testEveryKindReadsBack() {
    def doc as doctree.Node init everyKind();
    def back as doctree.Node init read(toHtml($doc));
    testing.assertEqual(len($back.children), len($doc.children));
    def i as int init 0;
    for (def c in $doc.children) {
        if ($c.kind != "paragraph") {
            testing.assertEqual($back.children[$i], doctree.normalize($c));
        }
        $i = $i + 1;
    }
}

func testStandaloneMeta() {
    def o as doctree.HtmlOptions;
    $o.standalone = true;
    def doc as doctree.Node init everyKind();
    def back as doctree.Node init doctree.fromHtml(
        html.parse(doctree.renderHtml($doc, $o)),
        lenient());
    testing.assertEqual($back.meta, $doc.meta);
}

# The renderer escapes a raw HTML block into text between blocks, which
# reads back as a paragraph of that text.
func testEscapedHtmlBlockReadsAsParagraph() {
    def raw as doctree.Node init n("html_block", []);
    $raw.text = "<div>x</div>";
    def back as doctree.Node init read(toHtml(n("document", [$raw])));
    testing.assertEqual(kinds($back), ["paragraph"]);
    testing.assertEqual(doctree.textOf($back), "<div>x</div>");
}

# --- the element mapping ---

func testHeadingsAndParagraphs() {
    def doc as doctree.Node init read("<h1 id=\"a\" class=\"b\" lang=\"en\" style=\"x\" " +
        "onclick=\"y\">One</h1><h6>Six</h6><p>Text</p>");
    testing.assertEqual(kinds($doc), ["heading", "heading", "paragraph"]);
    testing.assertEqual($doc.children[0].level, 1);
    testing.assertEqual($doc.children[1].level, 6);
    testing.assertEqual($doc.children[0].attrs, {"id": "a", "class": "b", "lang": "en"});
}

func testInlineElements() {
    def p as doctree.Node init first("<p><em>a</em><i>b</i><strong>c</strong><b>d</b><s>e</s>" +
        "<del>f</del>" +
        "<mark>g</mark><sub>h</sub><sup>i</sup><u>j</u><code>k</code><cite>l</cite>" +
        "<abbr title=\"t\">m</abbr><br></p>");
    def got as list of string init [];
    for (def c in $p.children) {
        $got[] = $c.kind;
    }
    testing.assertEqual(
        $got,
        [
            "emphasis",
            "emphasis",
            "strong",
            "strong",
            "strikethrough",
            "strikethrough",
            "highlight",
            "subscript",
            "superscript",
            "underline",
            "codespan",
            "cite",
            "abbr",
            "line_break"
        ]);
    testing.assertEqual($p.children[12].title, "t");
    testing.assertEqual($p.children[10].text, "k");
}

func testLinksAndImagesPassSafeUrl() {
    def p as doctree.Node init first("<p><a href=\"javascript:alert(1)\" title=\"t\">x</a>" +
        "<a href=\"java&#9;script:x\">y</a><img src=\"javascript:x\" alt=\"a\">" +
        "<a href=\"https://ok.dev\">z</a><a id=\"anchor\"></a></p>");
    testing.assertEqual($p.children[0].kind, "link");
    testing.assertEqual($p.children[0].url, "#");
    testing.assertEqual($p.children[0].title, "t");
    testing.assertEqual($p.children[1].url, "#");
    testing.assertEqual($p.children[2].kind, "image");
    testing.assertEqual($p.children[2].url, "#");
    testing.assertEqual($p.children[2].text, "a");
    testing.assertEqual($p.children[3].url, "https://ok.dev");
    testing.assertEqual($p.children[4].kind, "span");
    testing.assertEqual($p.children[4].attrs, {"id": "anchor"});
}

func testNonContentLeftOut() {
    def doc as doctree.Node init read("<head><title>T</title><style>p\{\}</style></head>" +
        "<script>alert(1)</script><p>a<script>x</script>b</p><template><p>t</p></template>" +
        "<iframe src=\"x\">f</iframe><object>o</object><form><input name=\"q\"><button>" +
        "Go</button>" +
        "<select><option>1</option></select><textarea>w</textarea><p>in form</p></form><!-- c -->");
    testing.assertEqual(kinds($doc), ["paragraph", "paragraph"]);
    testing.assertEqual(doctree.textOf($doc), "ab\nin form");
    testing.assertEqual($doc.meta.title, "T");
}

func testDivAndSpanKeepClass() {
    def doc as doctree.Node init read("<div class=\"x-deck-box\" id=\"d\"><p>a <span class=\"k\">" +
        "b</span></p></div>" +
        "<section><p>s</p></section>");
    testing.assertEqual(kinds($doc), ["container", "container"]);
    testing.assertEqual($doc.children[0].attrs, {"class": "x-deck-box", "id": "d"});
    def span as doctree.Node init $doc.children[0].children[0].children[1];
    testing.assertEqual($span.kind, "span");
    testing.assertEqual($span.attrs, {"class": "k"});
}

func testUnknownElementUnwrapped() {
    def doc as doctree.Node init read("<p>a <blink>b</blink> <kbd>c</kbd></p><marquee><p>d</p>" +
        "</marquee>");
    testing.assertEqual(kinds($doc), ["paragraph", "paragraph"]);
    testing.assertEqual(doctree.textOf($doc), "a b c\nd");
}

func testBlockInInlineFlattened() {
    def doc as doctree.Node init read("<h2>a<div>b</div></h2><p><a href=\"/x\"><div><p>c</p>" +
        "</div></a></p>");
    testing.assertEqual(doctree.textOf($doc), "a b\nc");
    testing.assertEqual($doc.children[1].children[0].kind, "link");
}

func testLooseInlineBecomesParagraph() {
    def doc as doctree.Node init read("Loose <b>text</b>\n<p>p</p>\n  \n" +
        "<blockquote>q<p>r</p></blockquote>");
    testing.assertEqual(kinds($doc), ["paragraph", "paragraph", "quote"]);
    testing.assertEqual(kinds($doc.children[2]), ["paragraph", "paragraph"]);
}

func testLists() {
    def doc as doctree.Node init read("<ol start=\"07\" type=\"a\"><li>a</li><li>b<ul><li>c</li>" +
        "</ul></li></ol>" +
        "<ul><li class=\"task-list-item\"><input type=\"checkbox\" disabled checked> done</li>" +
        "<li><input type=\"checkbox\"> open</li></ul><ol start=\"1\" type=\"1\"><li>x</li></ol>");
    def ol as doctree.Node init $doc.children[0];
    testing.assertTrue($ol.ordered);
    testing.assertEqual($ol.attrs, {"start": "7", "enumtype": "a"});
    testing.assertEqual($ol.children[1].children[1].kind, "list");
    def tasks as doctree.Node init $doc.children[1];
    testing.assertEqual($tasks.children[0].attrs, {"task": "true", "checked": "true"});
    testing.assertEqual($tasks.children[0].children[0].text, "done");
    testing.assertEqual($tasks.children[1].attrs, {"task": "true", "checked": "false"});
    testing.assertEqual($doc.children[2].attrs, {});
}

func testListStrayContentJoinsItem() {
    def l as doctree.Node init first("<ul><li>a</li><ul><li>b</li></ul></ul>");
    testing.assertEqual(len($l.children), 1);
    testing.assertEqual($l.children[0].children[1].kind, "list");
}

func testDefinitionList() {
    def dl as doctree.Node init first("<dl><dt>t</dt><dd>d</dd><div><dt>t2</dt><dd><p>d2</p></dd>" +
        "</div></dl>");
    def got as list of string init [];
    for (def c in $dl.children) {
        $got[] = $c.kind;
    }
    testing.assertEqual($got, ["def_term", "def_desc", "def_term", "def_desc"]);
}

func testTableSections() {
    def tbl as doctree.Node init first("<table><caption>Cap <b>b</b></caption><colgroup><col>" +
        "</colgroup>" +
        "<tfoot><tr><td>f</td></tr></tfoot><tbody><tr><td align=\"center\">b</td></tr></tbody>" +
        "<thead><tr><th>h1</th></tr><tr><th>h2</th></tr></thead></table>");
    testing.assertEqual($tbl.title, "Cap b");
    testing.assertEqual($tbl.attrs, {"headerRows": "2"});
    testing.assertEqual(doctree.textOf($tbl), "h1\nh2\nb\nf");
    testing.assertEqual($tbl.children[2].children[0].align, "center");
}

func testTableHeaderFromThRows() {
    def tbl as doctree.Node init first("<table><tr><th>a</th><th>b</th></tr><tr><th>r</th><td>" +
        "1</td></tr></table>");
    testing.assertEqual($tbl.attrs, {});
    def none as doctree.Node init first("<table><tr><td>a</td></tr></table>");
    testing.assertEqual($none.attrs, {"headerRows": "0"});
}

func testTableSpans() {
    def tbl as doctree.Node init first("<table><tbody><tr><td colspan=\" 3 \" rowspan=\"0\">" +
        "a</td></tr>" +
        "<tr><td>b</td></tr><tr><td>c</td></tr></tbody></table>");
    testing.assertEqual($tbl.children[0].children[0].attrs, {"colspan": "3", "rowspan": "3"});
}

func testPreAndCode() {
    def doc as doctree.Node init read("<pre class=\"k\"><code class=\"hl language-py\">x = 1\n" +
        "</code></pre>" +
        "<pre>\nplain <b>bold</b>\n</pre>");
    testing.assertEqual($doc.children[0].lang, "py");
    testing.assertEqual($doc.children[0].text, "x = 1\n");
    testing.assertEqual($doc.children[0].attrs, {"class": "k"});
    testing.assertEqual($doc.children[1].text, "plain bold\n");
}

func testFigure() {
    def fig as doctree.Node init first("<figure>\n<img src=\"a.png\" alt=\"A\">\n" +
        "<figcaption>The <em>cap</em></figcaption>\n</figure>");
    def got as list of string init [];
    for (def c in $fig.children) {
        $got[] = $c.kind;
    }
    testing.assertEqual($got, ["image", "caption"]);
}

func testSphinxAdmonition() {
    def ad as doctree.Node init first("<div class=\"admonition note\"><p " +
        "class=\"admonition-title\">Note</p><p>x</p></div>");
    testing.assertEqual($ad.kind, "admonition");
    testing.assertEqual($ad.lang, "note");
    testing.assertEqual($ad.title, "");
    testing.assertEqual($ad.attrs, {});
}

func testRendererClassesKeepTheRest() {
    def m as doctree.Node init first("<div class=\"math big\">\\[x\\]</div>");
    testing.assertEqual($m.kind, "math");
    testing.assertEqual($m.text, "x");
    testing.assertEqual($m.attrs, {"class": "big"});
    # Only the first class name decides: a container that merely has the class.
    testing.assertEqual(first("<div class=\"big math\">x</div>").kind, "container");
}

# --- strict ---

func strictUnknown() {
    readStrict("<p>a <blink>b</blink></p>");
}

func strictMisplaced() {
    readStrict("<li>a</li>");
}

func strictBlockInInline() {
    readStrict("<p><b><div>a</div></b></p>");
}

func strictListContent() {
    readStrict("<ul><li>a</li><p>b</p></ul>");
}

func strictTableContent() {
    readStrict("<table><tr><td>a</td>b</tr></table>");
}

func testStrictRefuses() {
    testing.assertThrows("strictUnknown", "doctree");
    testing.assertThrows("strictMisplaced", "doctree");
    testing.assertThrows("strictBlockInInline", "doctree");
    testing.assertThrows("strictListContent", "doctree");
    testing.assertThrows("strictTableContent", "doctree");
}

func testStrictReadsKnownHtml() {
    def h as string init toHtml(everyKind());
    testing.assertEqual(toHtml(readStrict($h)), $h);
    # Non-content is left out under strict too.
    testing.assertEqual(
        kinds(readStrict("<script>x</script><form><input></form><p>a</p>")),
        ["paragraph"]);
}

# --- refused attribute values ---

func testBadNumbersRefused() {
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td colspan=\"abc\">a</td></tr></table>"],
        "doctree");
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td colspan=\"0\">a</td></tr></table>"],
        "doctree");
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td rowspan=\"2px\">a</td></tr></table>"],
        "doctree");
    testing.assertThrowsArgs("read", ["<ol start=\"-1\"><li>a</li></ol>"], "doctree");
    testing.assertThrowsArgs("read", ["<ol type=\"disc\"><li>a</li></ol>"], "doctree");
}

# --- hostile input stays inside the caps ---

func testHugeSpansAreLimit() {
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td colspan=\"1000000000\">a</td></tr></table>"],
        "limit");
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td colspan=\"99999999999999999999999\">a</td></tr></table>"],
        "limit");
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td rowspan=\"1001\">a</td></tr></table>"],
        "limit");
    testing.assertThrowsArgs("read", ["<ol start=\"1234567890\"><li>a</li></ol>"], "limit");
    def tbl as doctree.Node init first("<table><tr><td colspan=\"1000\" rowspan=\"0001000\">" +
        "a</td></tr></table>");
    testing.assertEqual($tbl.children[0].children[0].attrs, {"colspan": "1000", "rowspan": "1000"});
}

func testRowspanZeroPastCap() {
    def rows as list of string init [];
    for (def i in 1..1001) {
        $rows[] = "<tr><td>x</td></tr>";
    }
    testing.assertThrowsArgs(
        "read",
        ["<table><tr><td rowspan=\"0\">a</td></tr>" + strings.join($rows, "") + "</table>"],
        "limit");
}

func testDeepParsedNestingIsLimit() {
    def src as string init strings.replicate("<div>", 220) + "x";
    testing.assertThrowsArgs("read", [$src], "limit");
    # Within the cap the nesting reads.
    def ok as doctree.Node init read(strings.replicate("<blockquote>", 150) + "x");
    testing.assertEqual(doctree.textOf($ok), "x");
}

# nest is `depth` html elements, one inside the other, around a text.
func nest(depth as int) as html.Node {
    def node as html.Node init html.text("x");
    for (def i in 1..$depth) {
        $node = html.element("span", [], [$node]);
    }
    return $node;
}

func readNode(node as html.Node) as doctree.Node {
    return doctree.fromHtml($node, lenient());
}

func testDeepBuiltNestingIsLimit() {
    # html.parse stops at 256 levels; a built tree is not bounded by it.
    testing.assertThrowsArgs("readNode", [nest(300)], "limit");
    testing.assertEqual(doctree.textOf(readNode(nest(190))), "x");
}

func testManyNodesIsLimit() {
    def kids as list of html.Node init [];
    def one as html.Node init html.element("br", [], []);
    for (def i in 1..500001) {
        $kids[] = $one;
    }
    testing.assertThrowsArgs("readNode", [html.element("p", [], $kids)], "limit");
}

func testHugeTextIsLimit() {
    def big as string init strings.replicate("a", 4194305);
    testing.assertThrowsArgs("readNode", [html.element("p", [], [html.text($big)])], "limit");
    testing.assertThrowsArgs(
        "readNode",
        [html.element("img", [html.attr("alt", $big)], [])],
        "limit");
}

func testWideTableWithinCaps() {
    def cells as string init strings.replicate("<td>c</td>", 200);
    def rows as string init strings.replicate("<tr>" + $cells + "</tr>", 50);
    def tbl as doctree.Node init first("<table>" + $rows + "</table>");
    testing.assertEqual(len($tbl.children), 50);
    testing.assertEqual(len($tbl.children[0].children), 200);
}

# --- extensions (M31.9) ---

# An extension node (a container or span with an x-<owner>-<name> class and
# data-* attributes) survives renderHtml and fromHtml unchanged: the tree
# read back renders the same HTML and reads back as the same tree.
func testExtensionThroughHtml() {
    def h as string init
        "<div class=\"note x-acme-callout\" data-tone=\"warm\"><p>Mind the gap.</p></div>" +
        "<p>Press <span class=\"x-acme-key\" data-key=\"k\">K</span></p>";
    def doc as doctree.Node init read($h);
    testing.assertEqual(doctree.extensionName($doc.children[0]), "x-acme-callout");
    testing.assertEqual($doc.children[0].attrs["data-tone"], "warm");
    def span as doctree.Node init $doc.children[1].children[1];
    testing.assertEqual(doctree.extensionName($span), "x-acme-key");
    testing.assertEqual($span.attrs["data-key"], "k");
    testing.assertEqual(toHtml($doc), $h);
    testing.assertTrue(read(toHtml($doc)) == $doc);
}

# --- numbers (M31.25) ---

func numH(level as int, s as string, id as string) as doctree.Node {
    def x as doctree.Node init n("heading", []);
    if ($s != "") {
        $x.children = [t($s)];
    }
    $x.level = $level;
    if ($id != "") {
        $x.attrs = {"id": $id};
    }
    return $x;
}

func numImg() as doctree.Node {
    def x as doctree.Node;
    $x.kind = "image";
    $x.text = "pic";
    $x.url = "p.png";
    return $x;
}

# numFig is a figure with a caption of `kids` (none when `captioned` is
# false) and a legend when `legend` is set.
func numFig(captioned as bool, kids as list of doctree.Node, legend as bool) as doctree.Node {
    def x as doctree.Node init n("figure", [numImg()]);
    if ($captioned) {
        $x.children[] = n("caption", $kids);
    }
    if ($legend) {
        $x.children[] = n("legend", [n("paragraph", [t("Leg")])]);
    }
    return $x;
}

func numTab(title as string) as doctree.Node {
    def x as doctree.Node init n("table", [n("row", [n("cell", [t("c")])])]);
    $x.title = $title;
    return $x;
}

func numOpts(perChapter as bool) as doctree.NumberOptions {
    def o as doctree.NumberOptions;
    $o.perChapter = $perChapter;
    return $o;
}

# A tree with every numbered kind: headings of three levels (one with inline
# markup, one empty), captioned figures (one with an empty caption, one with
# a legend), titled tables, and an uncaptioned figure and untitled table
# number() leaves alone; a contents list over them.
func numTree() as doctree.Node {
    def em as doctree.Node init numH(2, "Sub ", "");
    $em.children[] = n("emphasis", [t("em")]);
    return n(
        "document",
        [
            n("toc", []),
            numH(1, "One", "one"),
            numFig(true, [t("First "), n("emphasis", [t("cap")])], false),
            $em,
            numTab("T1"),
            numH(3, "Deep", ""),
            numFig(true, [], true),
            numFig(false, [], false),
            numTab(""),
            numH(1, "", ""),
            numH(1, "Two", "two"),
            numFig(true, [t("Second")], true),
            numTab("T2")
        ]);
}

# A numbered tree's HTML reads back as the numbered tree, so it renders the
# same HTML, numbered through the document and per chapter; the contents
# list reads back as the same toc.
func testNumberedHtmlRoundTrip() {
    for (def per in [false, true]) {
        def x as doctree.Node init doctree.number(numTree(), numOpts($per));
        def h as string init toHtml($x);
        testing.assertContains($h, "<span class=\"number\">");
        testing.assertTrue(read($h) == doctree.normalize($x));
        testing.assertEqual(again($h), $h);
        stable($x);
    }
    def per as doctree.Node init read(toHtml(doctree.number(numTree(), numOpts(true))));
    testing.assertEqual(doctree.attr($per.children[11], "number"), "3.1");
    testing.assertTrue($per.children[0] == n("toc", []));
}

# Numbering a tree read back from numbered HTML gives the same tree: the
# labels are numbers again, not text a second number goes in front of.
func testNumberingReadHtmlDoesNotDouble() {
    def x as doctree.Node init doctree.number(numTree(), numOpts(false));
    def back as doctree.Node init read(toHtml($x));
    testing.assertTrue(doctree.number($back, numOpts(false)) == $back);
    testing.assertEqual(toHtml(doctree.number($back, numOpts(false))), toHtml($x));
    testing.assertEqual(toHtml(doctree.number(read(toHtml($x)), numOpts(false))), toHtml($x));
}

# Both caption forms: a label and a colon before the caption, and a label
# alone, which is a number with no caption (a hand-numbered figure or table).
func testNumberLabelForms() {
    def fig as doctree.Node init first(
        "<figure><img src=\"p.png\" alt=\"pic\"><figcaption><p><span class=\"number\">" +
            "Figure 2.3:</span> Cap</p></figcaption></figure>");
    testing.assertEqual(doctree.attr($fig, "number"), "2.3");
    testing.assertTrue($fig.children[1] == n("caption", [t("Cap")]));
    def bare as doctree.Node init first(
        "<figure><img src=\"p.png\" alt=\"pic\"><figcaption><p><span class=\"number\">" +
            "Figure 4</span></p></figcaption></figure>");
    testing.assertEqual(doctree.attr($bare, "number"), "4");
    testing.assertEqual(len($bare.children), 1);
    def tab as doctree.Node init first(
        "<table><caption><span class=\"number\">Table 2:</span> Title</caption>" +
            "<tbody><tr><td>c</td></tr></tbody></table>");
    testing.assertEqual(doctree.attr($tab, "number"), "2");
    testing.assertEqual($tab.title, "Title");
    def tbare as doctree.Node init first(
        "<table><caption><span class=\"number\">Table 5</span></caption>" +
            "<tbody><tr><td>c</td></tr></tbody></table>");
    testing.assertEqual(doctree.attr($tbare, "number"), "5");
    testing.assertEqual($tbare.title, "");
    def h as doctree.Node init first("<h2 id=\"x\"><span class=\"number\">1.2</span> Title</h2>");
    testing.assertEqual($h.attrs, {"id": "x", "number": "1.2"});
    testing.assertTrue($h.children == [t("Title")]);
}

# Only the renderer's exact form is a number: any other shape stays a span
# (or the caption's text), in either mode.
func testNumberLabelLookalikes() {
    for (def src in [
        "<h2><span class=\"number\">1</span>Title</h2>",
        "<h2><span class=\"number extra\">1</span> Title</h2>",
        "<h2><span class=\"extra number\">1</span> Title</h2>",
        "<h2><span class=\"number\" title=\"t\">1</span> Title</h2>",
        "<h2><span class=\"number\"><em>1</em></span> Title</h2>",
        "<h2>A <span class=\"number\">1</span> Title</h2>",
        "<h2><span class=\"number\"></span> Title</h2>"
    ]) {
        testing.assertEqual(doctree.attr(first($src), "number"), "");
        testing.assertEqual(doctree.attr(readStrict($src).children[0], "number"), "");
        testing.assertEqual(again($src), $src);
    }
    for (def cap in [
        "<span class=\"number\">Fig. 3:</span> Cap",
        "<span class=\"number\">Figure 3</span> Cap",
        "<span class=\"number\">Figure :</span> Cap",
        "<span class=\"number\">Figure 3:</span>Cap",
        "<span class=\"number\">Table 3:</span> Cap"
    ]) {
        def src as string init "<figure><img src=\"p.png\" alt=\"pic\"><figcaption><p>" + $cap +
            "</p></figcaption></figure>";
        testing.assertEqual(doctree.attr(first($src), "number"), "");
        testing.assertEqual(again($src), $src);
    }
    for (def cap in [
        "<span class=\"number\">Table 2:</span>",
        "<span class=\"number\">Table 2</span> Title",
        "<span class=\"number\">Figure 2:</span> Title"
    ]) {
        def src as string init "<table><caption>" + $cap +
            "</caption><tbody><tr><td>c</td></tr></tbody></table>";
        testing.assertEqual(doctree.attr(first($src), "number"), "");
    }
}

# fromHtml's options are an optional last argument: left out, they are
# HtmlReadOptions{} (lenient).
func testFromHtmlOptionsOptional() {
    def lenient as doctree.HtmlReadOptions;
    def src as string init "<h1>T</h1><p>a <blink>b</blink></p><li>c</li>";
    testing.assertEqual(
        doctree.fromHtml(html.parse($src)),
        doctree.fromHtml(html.parse($src), $lenient));
}

# --- text kept apart, contents lists, references ---------------------

func testInlineBlocksKeepWordsApart() {
    testing.assertEqual(doctree.textOf(read("<b><p>one</p><p>two</p></b>")), "one two");
    testing.assertEqual(
        doctree.textOf(read("<p><a href=\"/x\"><h2>Title</h2><p>text</p> more</a></p>")),
        "Title text more");
}

func testAnsiNestedLists() {
    def t as doctree.Node init markdown.parse("- a\n  - b\n  1. c\n- d\n");
    testing.assertEqual(ansi.strip(doctree.render("ansi", $t)), "  - a\n    - b\n    1. c\n  - d");
    testing.assertEqual(
        ansi.strip(doctree.render("ansi", read("<ul><li>a<ul><li>b</li></ul>tail</li></ul>"))),
        "  - a\n    - b\n    tail");
}

func testCellTextOnOneLine() {
    def t as doctree.Node init read("<table><tr><td>x<br>y</td><td><ul><li>i1</li><li>i2</li>" +
        "</ul></td></tr></table>");
    def o as doctree.TextOptions;
    $o.onLoss = "drop";
    testing.assertEqual(strings.trim(doctree.renderText($t, $o)), "x y | i1 i2");
    def shown as string init ansi.strip(doctree.render("ansi", $t));
    testing.assertFalse(strings.contains($shown, "\n"));
}

func limitOf(t as doctree.Node) as string {
    try {
        doctree.render("html", $t);
    } catch (e) {
        return $e.kind;
    }
    return "";
}

# Contents lists and references are capped before they are built.
func testGeneratedLimits() {
    def navs as string init strings.replicate("<nav class=\"toc\"><li></li></nav>", 400);
    testing.assertEqual(limitOf(read($navs + strings.replicate("<h2>x</h2>", 400))), "limit");
    def many as string init "<h1 id=\"a\">" + strings.replicate("b", 20000) + "</h1>";
    def t as doctree.Node init read($many);
    def r as doctree.Node;
    $r.kind = "ref";
    $r.url = "#a";
    def p as doctree.Node;
    $p.kind = "paragraph";
    for (def k in 0..1000) {
        $p.children[] = $r;
    }
    $t.children[] = $p;
    testing.assertEqual(limitOf($t), "limit");
}

func testReferenceDecodesItsFragment() {
    def r as doctree.Node;
    $r.kind = "ref";
    $r.url = "#caf%C3%A9";
    def t as doctree.Node init read("<h1 id=\"caf\u00e9\">T</h1><p></p>");
    def p as doctree.Node;
    $p.kind = "paragraph";
    $p.children = [$r];
    $t.children = [$t.children[0], $p];
    testing.assertEqual(len(doctree.checkLinks($t)), 0);
    testing.assertContains(toHtml($t), "<p><a href=\"#caf%C3%A9\">T</a></p>");
}

func testXhtmlLanguageIsWellFormed() {
    def t as doctree.Node init read("<p>x</p>");
    $t.meta.lang = "e\u0001n";
    def o as doctree.HtmlOptions;
    $o.xhtml = true;
    $o.standalone = true;
    testing.assertContains(doctree.renderHtml($t, $o), "lang=\"e\ufffdn\" xml:lang=\"e\ufffdn\"");
}

# Elements outside their parent do not run into each other.
func testMisplacedElementsAreParagraphs() {
    def cases as map of string to string init {
        "<li>orphan</li><dt>t</dt><dd>d</dd>": "<p>orphan</p><p>t</p><p>d</p>",
        "<td>y</td><th>z</th><caption>c</caption>": "<p>y</p><p>z</p><p>c</p>",
        "a<li>b <b>c</b></li>d": "<p>a</p><p>b <strong>c</strong></p><p>d</p>",
        "<details><summary>S</summary>x</details>": "<p>S</p><p>x</p>"
    };
    for (def src in $cases) {
        testing.assertEqual(
            doctree.render("html", doctree.fromHtml(html.parse($src))),
            $cases[$src]);
    }
}

# --- one format's tree written in another ------------------------------------

func fmtNode(kind as string, text as string, url as string) as doctree.Node {
    def n as doctree.Node;
    $n.kind = $kind;
    $n.text = $text;
    $n.url = $url;
    return $n;
}

func written(fmt as string, t as doctree.Node, onLoss as string) as string {
    match ($fmt) {
        when "markdown" {
            def o as markdown.WriteOptions;
            $o.onLoss = $onLoss;
            return markdown.write($t, $o);
        }
        when "myst" {
            def o as myst.WriteOptions;
            $o.onLoss = $onLoss;
            return myst.write($t, $o);
        }
    }
    def o as rst.WriteOptions;
    $o.onLoss = $onLoss;
    return rst.write($t, $o);
}

func refusal(fmt as string, t as doctree.Node) as string {
    try {
        written($fmt, $t, "refuse");
    } catch (e) {
        testing.assertEqual($e.kind, "doctree");
        return $e.message;
    }
    return "";
}

# reST reads a lone paragraph of an item, a definition or a cell as its text:
# not a loss.
func testLoneParagraphsToRst() {
    def cases as map of string to string init {
        "- a\n\n- b\n": "- a\n\n- b\n",
        "1. one\n\n2. two\n": "1. one\n\n2. two\n",
        "- a\n\n  b\n- c\n": "- a\n\n  b\n\n- c\n",
        "- a\n\n  - b\n\n- c\n": "- a\n\n  - b\n\n- c\n"
    };
    for (def src in $cases) {
        for (def mode in ["refuse", "drop"]) {
            testing.assertEqual(written("rst", markdown.parse($src), $mode), $cases[$src]);
        }
    }
    def two as doctree.Node init markdown.parse("T\n: one\n: two\n");
    testing.assertTrue(strings.contains(refusal("rst", $two), "one definition after each term"));
    testing.assertEqual(written("rst", $two, "drop"), "T\n   one\n\n   two\n");
    def htmls as map of string to string init {
        "<ul><li>a</li><li><p>b</p></li></ul>": "- a\n\n- b\n",
        "<ul><li>a<ul><li>b</li></ul>after</li></ul>": "- a\n\n  - b\n\n  after\n",
        "<table><tr><th><p>H</p></th></tr><tr><td><p>v</p></td></tr></table>": "+---+\n| H |\n+===+\n| v |\n+---+\n"
    };
    for (def src in $htmls) {
        testing.assertEqual(
            written("rst", doctree.fromHtml(html.parse($src)), "refuse"),
            $htmls[$src]);
    }
}

# A reference's url and a note's id come from the label in every reader.
func testFootnotesBetweenFormats() {
    def md as doctree.Node init markdown.parse("Text.[^a] B[^2]\n\n[^a]: Note.\n\n[^2]: Two.\n");
    testing.assertEqual(
        written("rst", $md, "refuse"),
        "Text.\\ [1]_ B\\ [2]_\n\n.. [1] Note.\n\n.. [2] Two.\n");
    testing.assertEqual(
        written("myst", $md, "refuse"),
        "Text.[^1] B[^2]\n\n[^1]: Note.\n\n[^2]: Two.\n");
    def auto as doctree.Node init rst.parse("A [#]_ b [#n]_.\n\n.. [#] One.\n.. [#n] Two.\n");
    for (def fmt in ["markdown", "myst"]) {
        testing.assertEqual(
            written($fmt, $auto, "refuse"),
            "A [^1] b [^2].\n\n[^1]: One.\n\n[^2]: Two.\n");
    }
    # Markdown numbers by first reference and puts the notes last.
    def turned as doctree.Node init rst.parse(
        "A [2]_ b [1]_ c [*]_.\n\n.. [1] One.\n.. [2] Two.\n.. [*] Sym.\n\nEnd.\n");
    for (def fmt in ["markdown", "myst"]) {
        testing.assertTrue(strings.contains(refusal($fmt, $turned), "numbered by their first"));
        testing.assertEqual(
            written($fmt, $turned, "drop"),
            "A [^1] b [^2] c [^3].\n\nEnd.\n\n[^1]: Two.\n\n[^2]: One.\n\n[^3]: Sym.\n");
    }
    # A url that is not the note's is content.
    $md.children[0].children[1].url = "http://x.dev";
    testing.assertTrue(strings.contains(refusal("rst", $md), "/root/children/0/children/1/url"));
}

# Under "drop" every tree is written, and keeps the text the format can hold.
func testDropWritesEveryShape() {
    def cases as map of string to list of string init {
        "<dl><dt>a</dt><dd>c</dd></dl><dl><dt>x</dt><dd>y</dd></dl>": [
            "a\n: c\n\n<!-- -->\n\nx\n: y\n",
            "a\n   c\n\n..\n\nx\n   y\n"
        ],
        "<dl><dd>orphan</dd><dt>t</dt></dl>": ["t\n:\n", "t\n   ..\n"],
        "<dl><dt>a</dt><dt>b</dt><dd>c</dd></dl>": ["a\n:\nb\n: c\n", "a\n   ..\n\nb\n   c\n"],
        "<pre><code class=\"language-Py\">x</code></pre>": [
            "```Py\nx\n```\n",
            ".. code::\n\n   x\n"
        ],
        "<ul><li>a<ul><li>b</li></ul>after</li></ul>": [
            "- a\n\n  - b\n\n  after\n",
            "- a\n\n  - b\n\n  after\n"
        ],
        "<p>a <em>b<br></em></p>": ["a *b*\n", "a *b*\n"],
        "<table><tr><th>N</th><th>Q</th></tr><tr><td><ul><li>x</li></ul></td><td>4</td></tr>" +
            "<tr><td><p>one</p><p>two</p></td><td>a<br>b</td></tr></table>": [
            "| N | Q |\n| --- | --- |\n|  | 4 |\n| one two | a b |\n",
            "+-----+-----+\n| N   | Q   |\n+=====+=====+\n| - x | 4   |\n+-----+-----+\n" +
                "| one | a b |\n|     |     |\n| two |     |\n+-----+-----+\n"
        ]
    };
    for (def src in $cases) {
        def t as doctree.Node init doctree.fromHtml(html.parse($src));
        testing.assertEqual(written("markdown", $t, "drop"), $cases[$src][0]);
        testing.assertEqual(written("myst", $t, "drop"), $cases[$src][0]);
        testing.assertEqual(written("rst", $t, "drop"), $cases[$src][1]);
    }
    # A footnote without content, and references to nothing.
    def ref as doctree.Node init fmtNode("footnote_ref", "1", "#fn-1");
    def note as doctree.Node init fmtNode("footnote", "", "");
    $note.attrs = {"label": "1", "id": "fn-1"};
    def lost as doctree.Node init fmtNode("footnote_ref", "9", "");
    def p as doctree.Node init fmtNode("paragraph", "", "");
    $p.children = [fmtNode("text", "a", ""), $ref, $lost];
    def doc as doctree.Node init fmtNode("document", "", "");
    $doc.children = [$p, $note];
    testing.assertEqual(written("markdown", $doc, "drop"), "a\n");
    testing.assertEqual(written("rst", $doc, "drop"), "a\\ [1]_\n\n.. [1]\n");
}

# The losses of a pass are taken out together: a block with many of them is
# written a few times, not once for each.
func testDropManyLossesInOneBlock() {
    def cases as list of string init [
        "<table><tr><th>h</th></tr>" +
            strings.replicate("<tr><td><ul><li>x</li></ul></td></tr>", 300) + "</table>",
        "<ul>" + strings.replicate("<li>a<br></li>", 300) + "</ul>",
        "<p>" + strings.replicate("<em>a <b>c<br></b></em> x ", 100) + "</p>"
    ];
    for (def src in $cases) {
        def t as doctree.Node init doctree.fromHtml(html.parse($src));
        def t0 as time.Time init time.now();
        written("markdown", $t, "drop");
        testing.assertTrue(time.milliseconds(time.sub(time.now(), $t0)) < timeBudget(10000));
    }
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
