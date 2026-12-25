# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# doctree_number_test.j - tests for numbering (doctree_number.inc.j) and link
# checking (doctree_links.inc.j). Run with:
#
#     jennifer test modules/doctree_number_test.j
#
# Not an overlay (doctree_test.j is doctree's): it imports doctree with the
# readers and writers, so a numbered tree goes through each text writer and
# back, and the link checker reads each reader's trees.
use testing;
use strings;
import "./ansi.j" as ansi;
import "./doctree.j" as doctree;
import "./markdown.j" as markdown;
import "./rst.j" as rst;
import "./myst.j" as myst;

# --- helpers ---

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

func para(s as string) as doctree.Node {
    return n("paragraph", [t($s)]);
}

func doc(kids as list of doctree.Node) as doctree.Node {
    return n("document", $kids);
}

# h is a heading of `level`, with `id` when it is not "".
func h(level as int, s as string, id as string) as doctree.Node {
    def x as doctree.Node init n("heading", [t($s)]);
    $x.level = $level;
    if ($id != "") {
        $x.attrs = {"id": $id};
    }
    return $x;
}

func img(url as string) as doctree.Node {
    def x as doctree.Node;
    $x.kind = "image";
    $x.text = "pic";
    $x.url = $url;
    return $x;
}

# fig is a figure with a caption ("" for none) and `id` ("" for none).
func fig(caption as string, id as string) as doctree.Node {
    def x as doctree.Node init n("figure", [img("p.png")]);
    if ($caption != "") {
        $x.children[] = n("caption", [t($caption)]);
    }
    if ($id != "") {
        $x.attrs = {"id": $id};
    }
    return $x;
}

# tab is a one-cell table with a title ("" for none) and `id` ("" for none).
func tab(title as string, id as string) as doctree.Node {
    def x as doctree.Node init n("table", [n("row", [n("cell", [t("c")])])]);
    $x.title = $title;
    if ($id != "") {
        $x.attrs = {"id": $id};
    }
    return $x;
}

func ref(id as string, kids as list of doctree.Node) as doctree.Node {
    def x as doctree.Node init n("ref", $kids);
    $x.url = "#" + $id;
    return $x;
}

func link(url as string) as doctree.Node {
    def x as doctree.Node init n("link", [t("l")]);
    $x.url = $url;
    return $x;
}

func opts(first as int, last as int, perChapter as bool) as doctree.NumberOptions {
    def o as doctree.NumberOptions;
    $o.firstLevel = $first;
    $o.lastLevel = $last;
    $o.perChapter = $perChapter;
    return $o;
}

func defaults() as doctree.NumberOptions {
    def o as doctree.NumberOptions;
    return $o;
}

# numbers lists the `number` of every heading, figure and table of a tree in
# document order, "-" for one without.
func numbers(x as doctree.Node) as string {
    def out as list of string init [];
    for (def c in $x.children) {
        if ($c.kind == "heading" or $c.kind == "figure" or $c.kind == "table") {
            def num as string init doctree.attr($c, "number");
            if ($num == "") {
                $num = "-";
            }
            $out[] = $num;
        }
        def inner as string init numbers($c);
        if ($inner != "") {
            $out[] = $inner;
        }
    }
    return strings.join($out, " ");
}

func plainAnsi(x as doctree.Node) as string {
    return ansi.strip(doctree.render("ansi", $x));
}

func text(x as doctree.Node) as string {
    def o as doctree.TextOptions;
    $o.onLoss = "drop";
    return doctree.renderText($x, $o);
}

# A book: a figure and a table before the first chapter, then two chapters
# with sections, figures and tables; an uncaptioned figure and an untitled
# table are not numbered.
func book() as doctree.Node {
    return doc([
        fig("Front", "f0"),
        h(1, "One", "one"),
        h(2, "A", "a"),
        fig("First", "f1"),
        tab("T1", "t1"),
        h(3, "Deep", ""),
        fig("", ""),
        tab("", ""),
        h(2, "B", ""),
        fig("Second", ""),
        h(1, "Two", "two"),
        tab("T2", ""),
        n("quote", [fig("Quoted", "")]),
        h(3, "Skipped", "")
    ]);
}

# --- number ---

# The default numbers every level from the shallowest down, and figures and
# tables through the document; a skipped level counts as 0.
func testNumberDefaults() {
    testing.assertEqual(
        numbers(doctree.number(book(), defaults())),
        "1 1 1.1 2 1 1.1.1 - - 1.2 3 2 2 4 2.0.1");
    testing.assertEqual(defaults().lastLevel, 6);
}

# number's options are an optional last argument: left out, they are
# NumberOptions{}.
func testNumberOptionsOptional() {
    testing.assertEqual(doctree.number(book()), doctree.number(book(), defaults()));
}

# perChapter restarts figures and tables at each chapter: `chapter.n`, 0
# before the first.
func testNumberPerChapter() {
    testing.assertEqual(
        numbers(doctree.number(book(), opts(0, 6, true))),
        "0.1 1 1.1 1.1 1.1 1.1.1 - - 1.2 1.2 2 2.1 2.1 2.0.1");
}

# firstLevel and lastLevel pick the levels numbered; a chapter is a heading
# of firstLevel.
func testNumberLevels() {
    testing.assertEqual(
        numbers(doctree.number(book(), opts(2, 2, true))),
        "0.1 - 1 1.1 1.1 - - - 2 2.1 - 2.1 2.2 -");
    testing.assertEqual(
        numbers(doctree.number(book(), opts(1, 1, false))),
        "1 1 - 2 1 - - - - 3 2 2 4 -");
}

# A document title (rst's, class `title`) is not numbered, and the default
# first level skips it.
func testNumberSkipsDocumentTitle() {
    def x as doctree.Node init doctree.number(
        rst.parse("Doc\n===\n\nIntro\n-----\n\nSub\n~~~\n\nNext\n----\n"),
        defaults());
    testing.assertEqual(numbers($x), "- 1 1.1 2");
    testing.assertEqual(
        numbers(doctree.number(markdown.parse("## A\n\n### B\n\n## C\n"), defaults())),
        "1 1.1 2");
}

# Numbering a numbered tree gives the same tree; numbering it again with
# other options removes the numbers they do not give, but leaves a `number`
# on another kind alone.
func testNumberIsIdempotent() {
    def o as doctree.NumberOptions init opts(0, 6, true);
    def once as doctree.Node init doctree.number(book(), $o);
    testing.assertTrue(doctree.number($once, $o) == $once);
    testing.assertTrue(doctree.number($once, opts(1, 1, false)) ==
        doctree.number(book(), opts(1, 1, false)));
    def other as doctree.Node init $once;
    $other.children[5].attrs["number"] = "9.9";
    $other.children[6].attrs = {"number": "7"};
    def p as doctree.Node init para("x");
    $p.attrs = {"number": "keep"};
    $other.children[] = $p;
    def again as doctree.Node init doctree.number($other, $o);
    testing.assertEqual(numbers($again), numbers($once));
    testing.assertEqual(doctree.attr($again.children[14], "number"), "keep");
}

func numberFirst7() {
    doctree.number(book(), opts(7, 6, false));
}
func numberFirstNegative() {
    doctree.number(book(), opts(-1, 6, false));
}
func numberLast7() {
    doctree.number(book(), opts(0, 7, false));
}
func numberLast0() {
    doctree.number(book(), opts(0, 0, false));
}
func numberLastAboveFirst() {
    doctree.number(book(), opts(3, 2, false));
}
func numberBadLevel() {
    doctree.number(doc([h(7, "x", "")]), defaults());
}
func numberTooDeep() {
    def x as doctree.Node init para("x");
    for (def i in 0..200) {
        $x = n("quote", [$x]);
    }
    doctree.number(doc([$x]), defaults());
}

func testNumberRefuses() {
    for (def f in [
        "numberFirst7",
        "numberFirstNegative",
        "numberLast7",
        "numberLast0",
        "numberLastAboveFirst",
        "numberBadLevel"
    ]) {
        testing.assertThrows($f, "doctree");
    }
    testing.assertThrows("numberTooDeep", "limit");
}

# --- rendering numbers ---

func numbered() as doctree.Node {
    return doctree.number(
        doc([
            n("toc", []),
            h(1, "One", "one"),
            h(2, "Sub", ""),
            fig("Cap", "f"),
            tab("Title", "t"),
            n(
                "paragraph",
                [
                    ref("one", []),
                    t(", "),
                    ref("f", []),
                    t(", "),
                    ref("t", []),
                    t(", "),
                    ref("one", [t("own")]),
                    t(", "),
                    ref("u", [])
                ]),
            h(1, "Un", "u")
        ]),
        opts(1, 1, false));
}

# HTML: the label in a span of class `number`, one space, the text.
func testNumbersInHtml() {
    def got as string init doctree.render("html", numbered());
    testing.assertContains(
        $got,
        "<nav class=\"toc\" role=\"doc-toc\"><ul><li><a href=\"#one\"><span class=\"number\">1" +
            "</span> One</a><ul><li>Sub</li></ul></li><li><a href=\"#u\"><span class=\"number\">" +
            "2</span> Un</a></li></ul></nav>");
    testing.assertContains(
        $got,
        "<h1 id=\"one\"><span class=\"number\">1</span> One</h1><h2>Sub</h2>");
    testing.assertContains(
        $got,
        "<figcaption><p><span class=\"number\">Figure 1:</span> Cap</p></figcaption>");
    testing.assertContains($got, "<caption><span class=\"number\">Table 1:</span> Title</caption>");
    testing.assertContains(
        $got,
        "<p><a href=\"#one\">Section 1</a>, <a href=\"#f\">Figure 1</a>, " +
            "<a href=\"#t\">Table 1</a>, <a href=\"#one\">own</a>, " +
            "<a href=\"#u\">Section 2</a></p>");
    # A hand-numbered figure without a caption and table without a title get
    # the label alone; an unnumbered tree renders as before.
    def bare as doctree.Node init doc([fig("", ""), tab("", "")]);
    $bare.children[0].attrs = {"number": "4"};
    $bare.children[1].attrs = {"number": "5"};
    testing.assertEqual(
        doctree.render("html", $bare),
        "<figure><img src=\"p.png\" alt=\"pic\"><figcaption><p><span class=\"number\">Figure 4" +
            "</span></p></figcaption></figure><table><caption><span class=\"number\">Table 5" +
            "</span></caption><thead><tr><th>c</th></tr></thead><tbody></tbody></table>");
    testing.assertEqual(doctree.render("html", doc([h(1, "One", "")])), "<h1>One</h1>");
}

func testNumbersInAnsiAndText() {
    def got as string init plainAnsi(numbered());
    testing.assertTrue(strings.startsWith($got, "1 One\n  Sub\n2 Un\n\n1 One\n\nSub\n\n"));
    testing.assertContains($got, "Figure 1: Cap\n\nTable 1: Title\n");
    testing.assertContains($got, "Section 1, Figure 1, Table 1, own, Section 2\n\n2 Un");
    def txt as string init text(numbered());
    testing.assertTrue(strings.startsWith($txt, "- 1 One\n  - Sub\n- 2 Un\n\n1 One\n=====\n\n"));
    testing.assertContains($txt, "[pic] <p.png>\n\nFigure 1: Cap\n\nTable 1: Title\nc\n");
    testing.assertContains($txt, "Section 1, Figure 1, Table 1, own, Section 2\n");
    def bare as doctree.Node init doc([fig("", ""), tab("", "")]);
    $bare.children[0].attrs = {"number": "4"};
    $bare.children[1].attrs = {"number": "5"};
    testing.assertEqual(plainAnsi($bare), "[image] pic (p.png)\nFigure 4\n\nTable 5\nc\n-");
    testing.assertEqual(text($bare), "[pic] <p.png>\n\nFigure 4\n\nTable 5\nc\n-\n");
}

# --- the text writers ---

func numberedHeadings() as doctree.Node {
    return doctree.number(markdown.parse("# One\n\n## Sub\n\nText.\n\n# Two\n"), defaults());
}

# Markdown and MyST write a heading's number as an attribute, which reads
# back; reST has no place for it: refused, or dropped under "drop".
func testWritersKeepOrRefuseHeadingNumbers() {
    def x as doctree.Node init numberedHeadings();
    def mo as markdown.WriteOptions;
    def md as string init markdown.write($x, $mo);
    testing.assertContains($md, "# One \{number=\"1\"\}\n\n## Sub \{number=\"1.1\"\}");
    testing.assertTrue(doctree.normalize(markdown.parse($md)) == doctree.normalize($x));
    def yo as myst.WriteOptions;
    def my as string init myst.write($x, $yo);
    testing.assertTrue(doctree.normalize(myst.parse($my)) == doctree.normalize($x));
    testing.assertThrows("rstNumbered", "doctree");
    def ro as rst.WriteOptions;
    $ro.onLoss = "drop";
    testing.assertEqual(numbers(rst.parse(rst.write($x, $ro))), "- - -");
}

func rstNumbered() {
    def ro as rst.WriteOptions;
    rst.write(numberedHeadings(), $ro);
}

func numberedFigure() as doctree.Node {
    return doctree.number(myst.parse("```\{figure\} p.png\n\nCap\n```\n"), defaults());
}
func mdNumberedFigure() {
    def o as markdown.WriteOptions;
    markdown.write(numberedFigure(), $o);
}
func mystNumberedFigure() {
    def o as myst.WriteOptions;
    myst.write(numberedFigure(), $o);
}
func rstNumberedFigure() {
    def o as rst.WriteOptions;
    rst.write(numberedFigure(), $o);
}

# lostNumber reports whether `losses` lists the `number` of a tree's node.
func lostNumber(x as doctree.Node, caps as doctree.Caps) as bool {
    for (def l in doctree.losses($x, $caps)) {
        if ($l.what == "attrs/number") {
            return true;
        }
    }
    return false;
}

# A figure's or table's number is a loss in every text writer: refused, and
# listed by `losses` (Markdown has no figure at all).
func testWritersRefuseFloatNumbers() {
    for (def f in ["mdNumberedFigure", "mystNumberedFigure", "rstNumberedFigure"]) {
        testing.assertThrows($f, "doctree");
    }
    def numberedTable as doctree.Node init doctree.number(doc([tab("T", "")]), defaults());
    testing.assertTrue(lostNumber($numberedTable, markdown.WRITE_CAPS));
    for (def caps in [rst.WRITE_CAPS, myst.WRITE_CAPS]) {
        testing.assertTrue(lostNumber(numberedFigure(), $caps));
        testing.assertTrue(lostNumber($numberedTable, $caps));
    }
}

func mdToc() {
    def o as markdown.WriteOptions;
    markdown.write(doc([n("toc", []), h(1, "A", "")]), $o);
}

# A contents list: reST and MyST write their directive, which reads back;
# Markdown has none and refuses it.
func testWritersAndToc() {
    def x as doctree.Node init doc([n("toc", []), h(1, "A", "a")]);
    $x.children[0].attrs = {"depth": "2"};
    $x.children[0].title = "Contents";
    def ro as rst.WriteOptions;
    def r as string init rst.write($x, $ro);
    testing.assertContains($r, ".. contents:: Contents\n   :depth: 2\n");
    testing.assertTrue(doctree.normalize(rst.parse($r)).children[0] ==
        doctree.normalize($x).children[0]);
    def yo as myst.WriteOptions;
    def my as string init myst.write($x, $yo);
    testing.assertContains($my, "```\{contents\} Contents\n:depth: 2\n```\n");
    testing.assertTrue(doctree.normalize(myst.parse($my)) == doctree.normalize($x));
    testing.assertThrows("mdToc", "doctree");
}

# --- checkLinks and externalLinks ---

# what lists the issues as "kind what id @pointer line:col".
func what(x as doctree.Node) as list of string {
    def out as list of string init [];
    for (def i in doctree.checkLinks($x)) {
        $out[] = $i.kind + " " + $i.what + " " + $i.id + " @" + $i.pointer + " " +
            "{$i.line}:{$i.col}";
    }
    return $out;
}

func note(kind as string, id as string, backref as string) as doctree.Node {
    def x as doctree.Node init n($kind, [para("n")]);
    $x.attrs = {"id": $id, "label": "1"};
    if ($backref != "") {
        $x.attrs["backref"] = $backref;
    }
    return $x;
}

func noteRef(kind as string, id as string) as doctree.Node {
    def x as doctree.Node;
    $x.kind = $kind;
    $x.text = "1";
    $x.url = "#" + $id;
    return $x;
}

# Each issue kind, with the node's pointer.
func testCheckLinksFindsEachIssue() {
    def x as doctree.Node init doc([
        h(1, "A", "a"),
        n(
            "paragraph",
            [
                link("#a"),
                link("#gone"),
                link("#"),
                link("https://x.dev/#gone"),
                ref("a", []),
                ref("nowhere", []),
                noteRef("footnote_ref", "fn"),
                noteRef("footnote_ref", "fn-x"),
                noteRef("citation_ref", "cit-x")
            ]),
        note("footnote", "fn", "back-x"),
        h(2, "Again", "a"),
        para("bad"),
        para("empty")
    ]);
    $x.children[4].attrs = {"id": "two words"};
    $x.children[5].attrs = {"id": ""};
    testing.assertEqual(
        what($x),
        [
            "heading duplicate a @/root/children/3 0:0",
            "paragraph fragment two words @/root/children/4 0:0",
            "paragraph fragment  @/root/children/5 0:0",
            "link missing gone @/root/children/1/children/1 0:0",
            "ref missing nowhere @/root/children/1/children/5 0:0",
            "footnote_ref missing fn-x @/root/children/1/children/7 0:0",
            "citation_ref missing cit-x @/root/children/1/children/8 0:0",
            "footnote missing back-x @/root/children/2 0:0"
        ]);
}

# An id that is not a fragment as it is: white space, controls, and the
# characters a fragment does not take.
func testCheckLinksFragments() {
    for (def bad in ["a b", "a\tb", "a#b", "a%20b", "a<b", "a\"b", "a`b", "a\{b"]) {
        def p as doctree.Node init para("x");
        $p.attrs = {"id": $bad};
        testing.assertEqual(len(doctree.checkLinks(doc([$p]))), 1);
    }
    for (def good in ["a", "sec-1.2", "a_b:c", "café", "a/b?c"]) {
        def p as doctree.Node init para("x");
        $p.attrs = {"id": $good};
        testing.assertEqual(len(doctree.checkLinks(doc([$p]))), 0);
    }
}

# A link's fragment is compared with its escapes decoded; a bad escape is
# compared as written, and no id holds a `%`.
func testCheckLinksDecodesFragments() {
    def x as doctree.Node init doc([
        h(1, "Café", "café"),
        n("paragraph", [link("#caf%C3%A9"), link("#caf%C3"), link("#caf%zz")])
    ]);
    testing.assertEqual(
        what($x),
        [
            "link missing caf%C3 @/root/children/1/children/1 0:0",
            "link missing caf%zz @/root/children/1/children/2 0:0"
        ]);
}

# A reader's positions: a node without one reports its nearest positioned
# ancestor's, so an inline link reports its paragraph's.
func testCheckLinksPositions() {
    def x as doctree.Node init markdown.parse(
        "# Top \{#top\}\n\nText\nand [x](#nope).\n\n- item [y](#top)\n- [z](#gone)\n\n" +
            "## Top \{#top\}\n");
    testing.assertEqual(
        what($x),
        [
            "heading duplicate top @/root/children/3 9:1",
            "link missing nope @/root/children/1/children/1 3:1",
            "link missing gone @/root/children/2/children/1/children/0 7:1"
        ]);
}

# The readers' own documents are clean: their references reach their targets.
func testCheckLinksCleanCorpus() {
    for (def src in [
        "# Title\n\nSome *emphasis* and [a](https://x.dev \"t\").\n",
        "| a | b |\n|:--|--:|\n| 1 | 2 |\n\nText with a footnote[^1] and [^1].\n\n" +
            "[^1]: The note.\n",
        "## Sub \{#s .cls\}\n\nSee [the sub](#s).\n"
    ]) {
        testing.assertEqual(len(doctree.checkLinks(markdown.parse($src))), 0);
    }
    for (def src in [
        "Title\n=====\n\nSome *emphasis* and `a <https://x.dev>`_.\n",
        "Text [#]_ and [CIT]_ and [#]_.\n\n.. [#] A note.\n\n.. [#] Two.\n\n.. [CIT] A citation.\n",
        ".. contents:: Index\n\nOne\n===\n\nTwo\n---\n\nThree\n=====\n\nSee `One`_.\n"
    ]) {
        testing.assertEqual(len(doctree.checkLinks(rst.parse($src))), 0);
    }
    for (def src in [
        "(target)=\n## Section\n\nSee \{ref\}`target` and \{math\}`x^2`.\n",
        "```\{figure\} img.png\n:name: fig\n\nThe caption.\n```\n\nSee \{numref\}`fig`.\n"
    ]) {
        testing.assertEqual(len(doctree.checkLinks(myst.parse($src))), 0);
    }
}

# externalLinks lists every link and image URL that leaves the document, in
# order, with positions; a `#fragment` and an empty URL stay out.
func testExternalLinks() {
    def x as doctree.Node init markdown.parse(
        "# A \{#a\}\n\n[x](#a) [y](https://x.dev/p#q) [](other.md)\n\n![i](img.png) [e]()\n");
    def got as list of string init [];
    for (def l in doctree.externalLinks($x)) {
        $got[] = $l.kind + " " + $l.url + " @" + $l.pointer + " {$l.line}:{$l.col}";
    }
    testing.assertEqual(
        $got,
        [
            "link https://x.dev/p#q @/root/children/1/children/2 3:1",
            "link other.md @/root/children/1/children/4 3:1",
            "image img.png @/root/children/2/children/0 5:1"
        ]);
}

func linksTooDeep() {
    def x as doctree.Node init para("x");
    for (def i in 0..200) {
        $x = n("quote", [$x]);
    }
    doctree.checkLinks(doc([$x]));
}
func externalTooDeep() {
    def x as doctree.Node init para("x");
    for (def i in 0..200) {
        $x = n("quote", [$x]);
    }
    doctree.externalLinks(doc([$x]));
}
func linksBadRef() {
    doctree.checkLinks(doc([n("paragraph", [ref("", [])])]));
}

# The walks are capped as the renderers are, and refuse what they refuse.
func testLinkChecksRefuse() {
    testing.assertThrows("linksTooDeep", "limit");
    testing.assertThrows("externalTooDeep", "limit");
    testing.assertThrows("linksBadRef", "doctree");
}

# With firstLevel left out, a lastLevel above every heading numbers none.
func testLastLevelAboveEveryHeading() {
    def tree as doctree.Node init doc([h(2, "A", "a"), h(3, "B", "b")]);
    def o as doctree.NumberOptions;
    $o.lastLevel = 1;
    testing.assertEqual(doctree.number($tree, $o), $tree);
    $o.firstLevel = 2;
    def kind as string init "";
    try {
        doctree.number($tree, $o);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "doctree");
}
