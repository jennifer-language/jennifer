# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# doctree_pdf_test.j - tests for links (M31.23) and tagged PDF output
# (M31.24). Run with:
#
#     jennifer test modules/doctree_pdf_test.j
#
# Not an overlay (doctree_test.j is doctree's): it imports doctree, pdf and
# markdown, and reads what layoutPdf hands back (the pages' annotations, the
# document's named destinations) and the bytes pdf.render writes.
use testing;
use strings;
use encoding;
use binary;
use regex;
use maps;
use convert;
use lists;
import "./doctree.j" as doctree;
import "./html.j" as html;
import "./pdf.j" as pdf;
import "./markdown.j" as markdown;

# --- helpers ---

func laid(src as string) as doctree.PdfResult {
    return doctree.layoutPdf(markdown.parse($src), doctree.pdfDefaults());
}

func laidTree(t as doctree.Node) as doctree.PdfResult {
    return doctree.layoutPdf($t, doctree.pdfDefaults());
}

# annots is every link annotation of a laid-out document, as
# "page uri dest", in page order.
func annots(d as pdf.Document) as list of string {
    def out as list of string init [];
    def p as int init 0;
    for (def pg in $d.pages) {
        for (def a in $pg.annots) {
            $out[] = "{$p} " + $a.uri + " " + $a.dest;
        }
        $p = $p + 1;
    }
    return $out;
}

# destOf is the named destination `name` ("" page -1 when there is none).
func destOf(d as pdf.Document, name as string) as pdf.NamedDest {
    for (def x in $d.dests) {
        if ($x.name == $name) {
            return $x;
        }
    }
    return pdf.NamedDest{name: "", page: -1, y: 0};
}

func node(kind as string, kids as list of doctree.Node) as doctree.Node {
    def n as doctree.Node;
    $n.kind = $kind;
    $n.children = $kids;
    return $n;
}

func txt(s as string) as doctree.Node {
    def n as doctree.Node;
    $n.kind = "text";
    $n.text = $s;
    return $n;
}

func contains(b as bytes, s as string) as bool {
    return binary.contains($b, encoding.encode("utf-8", $s));
}

# pageText is the content streams of a laid-out document, joined.
func pageText(d as pdf.Document) as string {
    def parts as list of string init [];
    for (def pg in $d.pages) {
        $parts[] = $pg.content;
    }
    return strings.join($parts, "\n");
}

# --- external links ---

# A link that wraps gets one rectangle per line it is on, each over its
# words there, all opening its URL.
func testWrappedLinkOneRectPerLine() {
    def words as string init strings.join(strings.split(strings.replicate("word ", 40), " "), " ");
    def res as doctree.PdfResult init laid("Before [" + strings.trim($words) +
        "](https://e.example/a) after.");
    def pg as pdf.Page init $res.doc.pages[0];
    testing.assertTrue(len($pg.annots) >= 2);
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    def prevY as int init 100000;
    for (def a in $pg.annots) {
        testing.assertEqual($a.uri, "https://e.example/a");
        testing.assertEqual($a.dest, "");
        testing.assertTrue($a.x >= $o.margin);
        testing.assertTrue($a.x + $a.width <= $o.pageWidth - $o.margin);
        testing.assertTrue($a.width > 0);
        # Each line's rectangle sits below the one before, none overlapping.
        testing.assertTrue($a.y + $a.height <= $prevY);
        $prevY = $a.y;
    }
    # The first line's piece starts after "Before", the last ends before
    # "after.", so neither covers the whole column.
    testing.assertTrue($pg.annots[0].x > $o.margin);
    testing.assertEqual(len($res.unresolved), 0);
}

# A URL renderHtml refuses (html.safeUrl) gets no annotation; its text stays.
func testUnsafeUrlNoAnnotation() {
    def res as doctree.PdfResult init laid("[x](javascript:alert(1)) and [y](data:text/html,z)");
    testing.assertEqual(annots($res.doc), []);
    testing.assertContains(pageText($res.doc), "(x) Tj");
}

# A relative URL passes safeUrl as renderHtml passes it.
func testRelativeUrlLinks() {
    def res as doctree.PdfResult init laid("[x](other.html#a)");
    testing.assertEqual(annots($res.doc), ["0 other.html#a "]);
}

# Two links side by side on one line are two rectangles.
func testAdjacentLinksSeparate() {
    def res as doctree.PdfResult init laid("[a](https://a.example/)[b](https://b.example/)");
    testing.assertEqual(annots($res.doc), ["0 https://a.example/ ", "0 https://b.example/ "]);
    def pg as pdf.Page init $res.doc.pages[0];
    testing.assertEqual($pg.annots[0].x + $pg.annots[0].width, $pg.annots[1].x);
}

# A link inside emphasis or strong is a link too, drawn in the outer style.
func testLinkInsideStyledRun() {
    def res as doctree.PdfResult init laid("**bold [in](https://e.example/) bold**");
    testing.assertEqual(annots($res.doc), ["0 https://e.example/ "]);
    testing.assertContains(pageText($res.doc), "/Helvetica-Bold");
    testing.assertFalse(strings.contains(pageText($res.doc), "/Helvetica "));
}

# --- internal links and destinations ---

# A `#id` link is a GoTo to the named destination the heading landed as: on
# the heading's page, at the top of its first line.
func testGoToLandsOnTargetPage() {
    def res as doctree.PdfResult init laid(
        "See [there](#far).\n\n<!-- pagebreak -->\n\n" + '## Far {#far}' + "\n\ntext\n");
    testing.assertEqual(annots($res.doc), ["0  far"]);
    def d as pdf.NamedDest init destOf($res.doc, "far");
    testing.assertEqual($d.page, 1);
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    testing.assertEqual($d.y, $o.pageHeight - $o.margin);
    testing.assertEqual(len($res.unresolved), 0);
}

# A level-1 heading starts a new page: its destination is on that page, not
# at the foot of the one before.
func testDestAfterPageBreakOfHeading() {
    def res as doctree.PdfResult init laid("text\n\n" + '# One {#one}' + "\n\nbody\n");
    testing.assertEqual(destOf($res.doc, "one").page, 1);
}

# Every node with an id becomes a destination, unreferenced ones too (a
# viewer opens `file.pdf#name`); of two nodes with one id the first wins.
func testEveryIdIsADestination() {
    def p as doctree.Node init node("paragraph", [txt("first")]);
    $p.attrs = {"id": "dup"};
    def q as doctree.Node init node("paragraph", [txt("second")]);
    $q.attrs = {"id": "dup"};
    def s as doctree.Node init node("span", [txt("inner")]);
    $s.attrs = {"id": "sp"};
    def r as doctree.Node init node("paragraph", [txt("x "), $s]);
    def res as doctree.PdfResult init laidTree(node("document", [$p, $q, $r]));
    testing.assertEqual(len($res.doc.dests), 2);
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    testing.assertEqual(destOf($res.doc, "dup").y, $o.pageHeight - $o.margin);
    testing.assertTrue(destOf($res.doc, "sp").y < destOf($res.doc, "dup").y);
}

# A `#id` with no target is plain text, reported as checkLinks reports it.
func testMissingTargetPlainAndReported() {
    def res as doctree.PdfResult init laid("Go [nowhere](#nope) now.\n");
    testing.assertEqual(annots($res.doc), []);
    testing.assertEqual(len($res.unresolved), 1);
    def u as doctree.LinkIssue init $res.unresolved[0];
    testing.assertEqual($u.pointer, "/root/children/0/children/1");
    testing.assertEqual($u.kind, "link");
    testing.assertEqual($u.id, "nope");
    testing.assertEqual($u.what, "missing");
    testing.assertEqual($u.line, 1);
    # The document renders: no GoTo is left without its destination.
    testing.assertTrue(len(doctree.renderPdf(
        markdown.parse("Go [nowhere](#nope) now.\n"),
        doctree.pdfDefaults())) > 0);
}

# An id inside what the PDF drops (raw HTML) lands nowhere, so a link to it
# is reported.
func testTargetInDroppedNodeReported() {
    def raw as doctree.Node init node("html_block", [node("paragraph", [txt("x")])]);
    $raw.children[0].attrs = {"id": "gone"};
    def l as doctree.Node init node("link", [txt("to")]);
    $l.url = "#gone";
    def res as doctree.PdfResult init laidTree(node("document", [$raw, node("paragraph", [$l])]));
    testing.assertEqual(annots($res.doc), []);
    testing.assertEqual(len($res.unresolved), 1);
}

# A fragment is compared with its percent-escapes decoded, and a name of any
# script is a destination.
func testPercentEncodedFragment() {
    def h as doctree.Node init node("heading", [txt("Cafe")]);
    $h.level = 2;
    $h.attrs = {"id": "café"};
    def l as doctree.Node init node("link", [txt("go")]);
    $l.url = "#caf%C3%A9";
    def res as doctree.PdfResult init laidTree(node("document", [$h, node("paragraph", [$l])]));
    testing.assertEqual(annots($res.doc), ["0  café"]);
    def out as bytes init pdf.render($res.doc);
    testing.assertTrue(contains($out, "/D <636166c3a9>"));
    testing.assertTrue(contains($out, "/Names << /Dests "));
}

# --- notes ---

# A footnote reference jumps to its note, and the note's label back to the
# reference.
func testFootnoteRefAndBackLink() {
    def res as doctree.PdfResult init laid("Text[^1].\n\n[^1]: The note.\n");
    testing.assertEqual(annots($res.doc), ["0  fn-1", "0  fnref-1"]);
    def ref as pdf.NamedDest init destOf($res.doc, "fnref-1");
    def note as pdf.NamedDest init destOf($res.doc, "fn-1");
    testing.assertEqual($ref.page, 0);
    testing.assertTrue($note.y < $ref.y);
    # The back link sits over the note's label, at the note's first line.
    def back as pdf.LinkAnnot init $res.doc.pages[0].annots[1];
    testing.assertEqual($back.x, doctree.pdfDefaults().margin);
    testing.assertTrue($back.y < $note.y and $back.y + $back.height <= $note.y);
    testing.assertEqual(len($res.unresolved), 0);
}

# A note reference without its note, and a back link to a reference that is
# not there, are reported.
func testDeadNoteLinksReported() {
    def r as doctree.Node init node("footnote_ref", []);
    $r.text = "9";
    $r.url = "#fn-9";
    def f as doctree.Node init node("footnote", [node("paragraph", [txt("n")])]);
    $f.attrs = {"label": "1", "backref": "fnref-x"};
    def res as doctree.PdfResult init laidTree(node("document", [node("paragraph", [$r]), $f]));
    testing.assertEqual(annots($res.doc), []);
    def ids as list of string init [];
    for (def u in $res.unresolved) {
        $ids[] = $u.kind + " " + $u.id;
    }
    testing.assertEqual($ids, ["footnote_ref fn-9", "footnote fnref-x"]);
}

# --- generated contents and references ---

# A contents list's entries jump to their headings; a `ref` is a link.
func testTocAndRefLink() {
    def toc as doctree.Node init node("toc", []);
    def h1 as doctree.Node init node("heading", [txt("Alpha")]);
    $h1.level = 2;
    $h1.attrs = {"id": "alpha"};
    def h2 as doctree.Node init node("heading", [txt("Beta")]);
    $h2.level = 2;
    $h2.attrs = {"id": "beta"};
    def ref as doctree.Node init node("ref", []);
    $ref.url = "#beta";
    def res as doctree.PdfResult init laidTree(node(
        "document",
        [$toc, $h1, node("paragraph", [txt("see "), $ref]), $h2]));
    testing.assertEqual(annots($res.doc), ["0  alpha", "0  beta", "0  beta"]);
    testing.assertEqual(len($res.unresolved), 0);
}

# --- numbers ---

# A heading's, figure's and table's `number` is printed in front of its
# text, caption or title.
func testNumbersPrinted() {
    def h as doctree.Node init node("heading", [txt("Intro")]);
    $h.level = 2;
    $h.attrs = {"number": "1.2"};
    def cap as doctree.Node init node("caption", [txt("A cat")]);
    def img as doctree.Node init node("image", []);
    $img.text = "cat";
    def fig as doctree.Node init node("figure", [$img, $cap]);
    $fig.attrs = {"number": "3"};
    def bare as doctree.Node init node("figure", [$img]);
    $bare.attrs = {"number": "4"};
    def row as doctree.Node init node("row", [node("cell", [txt("c")])]);
    def tab as doctree.Node init node("table", [$row]);
    $tab.title = "Sizes";
    $tab.attrs = {"number": "2"};
    def res as doctree.PdfResult init laidTree(node("document", [$h, $fig, $bare, $tab]));
    def t as string init pageText($res.doc);
    testing.assertContains($t, "(1.2 Intro) Tj");
    testing.assertContains($t, "(Figure) Tj");
    testing.assertContains($t, "(3:) Tj");
    testing.assertContains($t, "(4) Tj");
    testing.assertContains($t, "(Table) Tj");
    testing.assertContains($t, "(2:) Tj");
    testing.assertContains($t, "(Sizes) Tj");
}

# --- the pdf module ---

func goToDoc(dest as string) as pdf.Document {
    def pg as pdf.Page init pdf.goTo(pdf.page(200, 200), 10, 10, 50, 12, $dest);
    def d as pdf.Document init pdf.addPage(pdf.document(), $pg);
    return pdf.destinations($d, [pdf.NamedDest{name: "here", page: 0, y: 150}]);
}

# goTo and destinations write a GoTo action and the catalog's name tree.
func testPdfGoToAndNameTree() {
    def out as bytes init pdf.render(goToDoc("here"));
    testing.assertTrue(contains($out, "/A << /Type /Action /S /GoTo /D <68657265> >>"));
    testing.assertTrue(contains($out, "<< /Names [<68657265> [3 0 R /XYZ null 150 null]] >>"));
}

func renderGoTo(dest as string) {
    pdf.render(goToDoc($dest));
}

func addDests(names as list of string) {
    def d as list of pdf.NamedDest init [];
    for (def n in $names) {
        $d[] = pdf.NamedDest{name: $n, page: 0, y: 0};
    }
    pdf.destinations(pdf.document(), $d);
}

func addDestPage(page as int) {
    pdf.destinations(pdf.document(), [pdf.NamedDest{name: "a", page: $page, y: 0}]);
}

# A link to a name the document lacks, a repeated or empty name and a
# negative page are refused.
func testPdfDestRefusals() {
    testing.assertThrowsArgs("renderGoTo", ["nowhere"], "pdf");
    testing.assertThrowsArgs("addDests", [["a", "a"]], "pdf");
    testing.assertThrowsArgs("addDests", [[""]], "pdf");
    testing.assertThrowsArgs("addDestPage", [-1], "pdf");
    testing.assertThrowsArgs("emptyGoTo", [], "pdf");
}

func emptyGoTo() {
    pdf.goTo(pdf.page(10, 10), 0, 0, 1, 1, "");
}

# A destination past the last page is refused at render.
func testPdfDestPastLastPage() {
    def d as pdf.Document init pdf.addPage(pdf.document(), pdf.page(100, 100));
    $d = pdf.destinations($d, [pdf.NamedDest{name: "a", page: 3, y: 0}]);
    testing.assertThrowsArgs("renderDoc", [$d], "pdf");
}

func renderDoc(d as pdf.Document) {
    pdf.render($d);
}

# The DrawOp form records the same annotation as goTo.
func testPdfGoToDrawOp() {
    def a as pdf.Page init pdf.goTo(pdf.page(100, 100), 1, 2, 3, 4, "n");
    def ops as list of pdf.DrawOp init [
        pdf.DrawOp.GoTo{x: 1, y: 2, width: 3, height: 4, dest: "n"}
    ];
    testing.assertEqual(pdf.draw(pdf.page(100, 100), $ops), $a);
}

# --- tagged PDF (M31.24) ---

# The font-module TrueType fixture (glyphs A / B / C), as pdf_test.j has it:
# tagged output embeds every font, so the tagged samples are written in A, B
# and C.
def const TTF as string init "AAEAAAALAIAAAwAwT1MvMkdkQxAAAAE4AAAAYGNtYXAADACWAAABqAAAADRnbHlm830" +
    "+jQAAAegAAABGaGVhZC9UHlgAAAC8AAAANmhoZWEFwAJdAAAA9AAAACRobXR4CcQBGAAAAZgAAAAQa2Vybv/" +
    "y//AAAAIwAAAAHmxvY2EALwAaAAAB3AAAAAptYXhwAAgACwAAARgAAAAgbmFtZUAEQAgAAAJQAAAAaXBvc3Q" +
    "AUAAlAAACvAAAACoAAQAAAAEAAMWqXcpfDzz1AAED6AAAAADmj+1eAAAAAOaP7V4AZAAAArwCvAAAAAMAAgA" +
    "AAAAAAAABAAADIP84AFoCvABQAGQB9AABAAAAAAAAAAAAAAAAAAAABAABAAAABAAFAAEAAwABAAIAAAAAAAA" +
    "AAAAAAAAAAQABAAICcQGQAAUABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAA" +
    "AAAAAAD8/Pz8AAABBAEMDDP8kAGQAAAAAAAAAAAAAAAAB9AK8AAAAIAAAAlgAAAJYAGQCWABQArwAZAAAAAI" +
    "AAAADAAAAFAADAAEAAAAUAAQAIAAAAAQABAABAAAAQ///AAAAQf///8AAAQAAAAAAAAAAAAwAGgAjAAAAAQB" +
    "kAAAB9AK8AAIAADMhA2QBkMgCvAAAAQBkAAABwgJYAAQAADMRIBEQZAFeAlj+1P7U//8BLAAAArwCvAAHAAE" +
    "AyAAAAAAAAAABAAAAGgABAAIADAABAAAAAQAC/84AAQAD/+IAAAAAAAQANgABAAAAAAABAAoAAAABAAAAAAA" +
    "CAAcACgADAAEECQABABQAEQADAAEECQACAA4AJUplbkZpeHR1cmVSZWd1bGFyAEoAZQBuAEYAaQB4AHQAdQB" +
    "yAGUAUgBlAGcAdQBsAGEAcgAAAAACAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAkACUAJgAA";

# A tiny RGB PNG, drawn for the image samples.
def const PNG as string init "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAGCAIAAABxZ0isAAAAGklEQVR42mNkYGBQYBD" +
    "BRCwMGiIMDFgQPSQAwgMFakXvt1IAAAAASUVORK5CYII=";

# taggedOpts draws every role in the fixture face, tagged.
func taggedOpts() as doctree.PdfOptions {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    def f as pdf.LoadedFont init pdf.loadFont("Fix", encoding.fromText("base64", TTF));
    $o.bodyFace = $f;
    $o.boldFace = $f;
    $o.italicFace = $f;
    $o.monoFace = $f;
    $o.headingFace = $f;
    $o.unencodable = "";
    $o.tagged = true;
    $o.images = {"p.png": pdf.loadImage("Pic", encoding.fromText("base64", PNG))};
    $o.tableHeaderFill = doctree.gray(230);
    $o.codeFill = doctree.gray(240);
    $o.quoteFill = doctree.gray(240);
    return $o;
}

# tdoc is a document with the title and language tagged output needs.
func tdoc(kids as list of doctree.Node) as doctree.Node {
    def d as doctree.Node init node("document", $kids);
    $d.meta.title = "ABC";
    $d.meta.lang = "en";
    return $d;
}

func head(level as int, s as string) as doctree.Node {
    def h as doctree.Node init node("heading", [txt($s)]);
    $h.level = $level;
    return $h;
}

func para(s as string) as doctree.Node {
    return node("paragraph", [txt($s)]);
}

func img(alt as string, url as string) as doctree.Node {
    def i as doctree.Node init node("image", []);
    $i.text = $alt;
    $i.url = $url;
    return $i;
}

func cell(s as string) as doctree.Node {
    return node("cell", [txt($s)]);
}

# outline is the structure tree, one element per line, indented by depth,
# with its alt text, ID and attributes.
func outline(d as pdf.Document) as string {
    def kidsOf as list of list of int init [];
    def hasParent as list of bool init [];
    for (def e in $d.structure) {
        $kidsOf[] = [];
        $hasParent[] = false;
    }
    for (def k in $d.structKids) {
        if ($k.kind == "elem") {
            $kidsOf[$k.elem][] = $k.ref;
            $hasParent[$k.ref] = true;
        }
    }
    def lines as list of string init [];
    for (def i in 0..len($d.structure)) {
        if (not $hasParent[$i]) {
            $lines = outlineAt($d, $kidsOf, $i, 0, $lines);
        }
    }
    return strings.join($lines, "\n");
}

func outlineAt(
    d as pdf.Document,
    kidsOf as list of list of int,
    i as int,
    depth as int,
    lines as list of string) as list of string {
    def e as pdf.StructElem init $d.structure[$i];
    def line as string init strings.replicate("  ", $depth) + $e.tag;
    if ($e.alt != "") {
        $line = $line + " alt=" + $e.alt;
    }
    if ($e.id != "") {
        $line = $line + " id";
    }
    for (def k in lists.sort(maps.keys($e.attrs))) {
        $line = $line + " " + $k + "=" + $e.attrs[$k];
    }
    def out as list of string init $lines;
    $out[] = $line;
    for (def c in $kidsOf[$i]) {
        $out = outlineAt($d, $kidsOf, $c, $depth + 1, $out);
    }
    return $out;
}

# Every kind the layout tags, in one document: its structure tree.
func testTaggedTreeOfEveryKind() {
    def link as doctree.Node init node("link", [txt("AB")]);
    $link.url = "https://e.example/";
    def li as doctree.Node init node("list", [node("item", [txt("A")]), node("item", [txt("B")])]);
    $li.ordered = true;
    def hr as doctree.Node init node("row", [cell("A"), cell("B")]);
    def wide as doctree.Node init cell("C");
    $wide.attrs = {"colspan": "2"};
    def tab as doctree.Node init node("table", [$hr, node("row", [$wide])]);
    $tab.attrs = {"headerRows": "1"};
    $tab.title = "AB";
    def code as doctree.Node init node("code", []);
    $code.text = "ABC";
    def math as doctree.Node init node("math", []);
    $math.text = "A";
    def fig as doctree.Node init node("figure", [img("CAB", "p.png"), node("caption", [txt("C")])]);
    def deco as doctree.Node init img("", "p.png");
    $deco.attrs = {"decorative": "true"};
    def ref as doctree.Node init node("footnote_ref", []);
    $ref.text = "A";
    $ref.url = "#n1";
    $ref.attrs = {"id": "r1"};
    def note as doctree.Node init node("footnote", [para("B")]);
    $note.attrs = {"id": "n1", "label": "A", "backref": "r1"};
    def dl as doctree.Node init node(
        "definition_list",
        [node("def_term", [txt("A")]), node("def_desc", [txt("B")])]);
    def lb as doctree.Node init node("line_block", [node("line", [txt("A")])]);
    def d as doctree.Node init tdoc([
        head(1, "ABC"),
        node("paragraph", [txt("A "), $link, txt(" B"), $ref]),
        $li,
        $tab,
        node("quote", [para("C")]),
        $code,
        $math,
        $fig,
        node("paragraph", [$deco]),
        $dl,
        $lb,
        node("thematic_break", []),
        head(2, "B"),
        $note
    ]);
    def res as doctree.PdfResult init doctree.layoutPdf($d, taggedOpts());
    testing.assertEqual(
        outline($res.doc),
        strings.join(
            [
                "Document",
                "  H1",
                "  P",
                "    Link alt=AB",
                "    Link alt=[A]",
                "  L ListNumbering=Decimal",
                "    LI",
                "      Lbl",
                "      LBody",
                "        P",
                "    LI",
                "      Lbl",
                "      LBody",
                "        P",
                "  Table",
                "    Caption",
                "      P",
                "    TR",
                "      TH Scope=Column",
                "      TH Scope=Column",
                "    TR",
                "      TD ColSpan=2",
                "  BlockQuote",
                "    P",
                "  Code",
                "  Formula alt=A",
                "  Div",
                "    Figure alt=CAB",
                "    Caption",
                "      P",
                "  Div",
                "    P",
                "    P",
                "  Div",
                "    P",
                "  H2",
                "  Note id",
                "    Lbl",
                "      Link alt=[A]",
                "    P"
            ],
            "\n"));
    testing.assertEqual($res.doc.lang, "en");
    testing.assertTrue($res.doc.pdfua);
}

# mcidsOf is the MCIDs a page's content begins, with the tag of each, as
# "tag mcid", in content order.
func mcidsOf(pg as pdf.Page) as list of string {
    def out as list of string init [];
    for (def m in regex.findAll('(?m)^/[A-Za-z0-9]+ <</MCID [0-9]+>> BDC$', $pg.content)) {
        $out[] = regex.replace('^/([A-Za-z0-9]+) <</MCID ([0-9]+)>> BDC$', $m.text, "$1 $2");
    }
    return $out;
}

# Every MCID a page's content begins is claimed by exactly one element, whose
# tag the sequence carries; every annotation is claimed by a Link; the
# content holds no unbalanced sequence.
func testTaggedMcidsMatchContent() {
    def words as string init strings.trim(strings.replicate("AB CA BC ", 400));
    def l as doctree.Node init node("link", [txt("ABC CBA")]);
    $l.url = "https://e.example/";
    def kids as list of doctree.Node init [head(1, "A")];
    for (def i in 0..6) {
        $kids[] = node("paragraph", [txt($words + " "), $l, txt(" C")]);
    }
    def res as doctree.PdfResult init doctree.layoutPdf(tdoc($kids), taggedOpts());
    def d as pdf.Document init $res.doc;
    testing.assertTrue(len($d.pages) > 1);
    def claimed as map of string to string init {};
    def annots as map of string to string init {};
    for (def k in $d.structKids) {
        if ($k.kind == "mcid") {
            def key as string init "{$k.page} {$k.ref}";
            testing.assertFalse(maps.has($claimed, $key));
            $claimed[$key] = $d.structure[$k.elem].tag;
        }
        if ($k.kind == "annot") {
            $annots["{$k.page} {$k.ref}"] = $d.structure[$k.elem].tag;
        }
    }
    def seen as int init 0;
    def p as int init 0;
    for (def pg in $d.pages) {
        for (def m in mcidsOf($pg)) {
            def parts as list of string init strings.split($m, " ");
            testing.assertEqual($claimed["{$p} " + $parts[1]], $parts[0]);
            $seen = $seen + 1;
        }
        testing.assertEqual(
            len(regex.findAll('(?m)^/[A-Za-z0-9]+ .*BDC$|^/Artifact BMC$', $pg.content)),
            len(regex.findAll('(?m)^EMC$', $pg.content)));
        for (def i in 0..len($pg.annots)) {
            testing.assertEqual($annots["{$p} {$i}"], "Link");
        }
        $p = $p + 1;
    }
    testing.assertEqual($seen, len($claimed));
    testing.assertEqual(len($annots), 6);
}

# unmarked lists the painting operators of a page's content outside every
# marked-content sequence and artifact: text shown, a path painted, an image
# drawn.
func unmarked(content as string) as list of string {
    def out as list of string init [];
    def depth as int init 0;
    for (def ln in strings.split($content, "\n")) {
        if (strings.endsWith($ln, " BDC") or strings.endsWith($ln, " BMC")) {
            $depth = $depth + 1;
        } elseif ($ln == "EMC") {
            $depth = $depth - 1;
        } elseif ($depth == 0 and
            (strings.endsWith($ln, " Tj") or strings.endsWith($ln, " Do") or
            $ln == "f" or $ln == "S")) {
            $out[] = $ln;
        }
    }
    return $out;
}

# Tagged, every piece of content is marked or an artifact: the fills behind a
# heading, code, a quotation (spliced in once its height is known) and a
# table header, the grid and a rule.
func testTaggedNothingUnmarked() {
    def o as doctree.PdfOptions init taggedOpts();
    $o.headingStyles = [doctree.headingStyle(doctree.gray(200))];
    $o.quoteRule = doctree.gray(100);
    $o.codeBorder = doctree.gray(100);
    def code as doctree.Node init node("code", []);
    $code.text = "ABC";
    def tab as doctree.Node init node("table", [node("row", [cell("A"), cell("B")])]);
    $tab.attrs = {"headerRows": "1"};
    def d as doctree.Node init tdoc([
        head(1, "A"),
        node("quote", [para("B"), para("C")]),
        $code,
        $tab,
        node("thematic_break", []),
        node("paragraph", [img("B", "p.png")])
    ]);
    def res as doctree.PdfResult init doctree.layoutPdf($d, $o);
    for (def pg in $res.doc.pages) {
        testing.assertEqual(unmarked($pg.content), []);
    }
    # Untagged, the same content is all unmarked.
    $o.tagged = false;
    testing.assertTrue(len(unmarked(doctree.layoutPdf($d, $o).doc.pages[0].content)) > 5);
}

# The rendered file carries the structure tree, MarkInfo, the language, the
# title shown, the tab order and the PDF/UA identification.
func testTaggedRender() {
    def out as bytes init doctree.renderPdf(tdoc([head(1, "A"), para("B")]), taggedOpts());
    for (def s in [
        "/StructTreeRoot ",
        "/MarkInfo << /Marked true >>",
        "/ViewerPreferences << /DisplayDocTitle true >>",
        "/Lang (en)",
        "/StructParents 0 /Tabs /S",
        "/Type /StructElem /S /H1 ",
        "<pdfuaid:part>1</pdfuaid:part>",
        "<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">ABC</rdf:li>",
        "/ID [<"
    ]) {
        testing.assertTrue(contains($out, $s));
    }
    testing.assertFalse(contains($out, "/OutputIntents"));
    testing.assertFalse(contains($out, "pdfaid:part"));
}

# PDF/A-2b adds the sRGB output intent and its identification.
func testPdfaRender() {
    def o as doctree.PdfOptions init taggedOpts();
    $o.pdfa = "2b";
    def out as bytes init doctree.renderPdf(tdoc([head(1, "A")]), $o);
    testing.assertTrue(contains($out, "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1"));
    testing.assertTrue(contains($out, "<pdfaid:part>2</pdfaid:part><pdfaid:conformance>B"));
    testing.assertTrue(contains($out, "<pdfaSchema:prefix>pdfuaid</pdfaSchema:prefix>"));
    # PDF/A on its own is untagged.
    $o.tagged = false;
    def plain as bytes init doctree.renderPdf(tdoc([head(1, "A")]), $o);
    testing.assertTrue(contains($plain, "<pdfaid:part>2</pdfaid:part>"));
    testing.assertFalse(contains($plain, "/StructTreeRoot"));
    testing.assertFalse(contains($plain, "pdfuaid"));
}

# Untagged output by default: no structure, no marked content.
func testTaggedIsOptIn() {
    testing.assertFalse(doctree.pdfDefaults().tagged);
    testing.assertEqual(doctree.pdfDefaults().pdfa, "");
    def o as doctree.PdfOptions init taggedOpts();
    $o.tagged = false;
    def res as doctree.PdfResult init doctree.layoutPdf(tdoc([head(1, "A"), para("B")]), $o);
    testing.assertEqual(len($res.doc.structure), 0);
    testing.assertFalse(strings.contains($res.doc.pages[0].content, "BDC"));
}

# A dead internal link under tagging: its annotation goes, its Link is a
# Span, and the file still checks.
func testTaggedDeadLinkIsSpan() {
    def l as doctree.Node init node("link", [txt("AB")]);
    $l.url = "#nowhere";
    def res as doctree.PdfResult init doctree.layoutPdf(
        tdoc([head(1, "A"), node("paragraph", [$l])]),
        taggedOpts());
    testing.assertContains(outline($res.doc), "    Span");
    testing.assertEqual(len($res.doc.pages[0].annots), 0);
    testing.assertTrue(len(pdf.render($res.doc)) > 0);
}

# Decorative pictures are artifacts; a picture with alt text a Figure.
func testTaggedImages() {
    def deco as doctree.Node init img("", "p.png");
    $deco.attrs = {"decorative": "true"};
    def res as doctree.PdfResult init doctree.layoutPdf(
        tdoc([head(1, "A"), node("paragraph", [$deco]), node("paragraph", [img("B", "p.png")])]),
        taggedOpts());
    testing.assertEqual(outline($res.doc), "Document\n  H1\n  Figure alt=B");
    testing.assertContains($res.doc.pages[0].content, "/Artifact BMC\nq\n");
}

func layoutTagged(d as doctree.Node) {
    doctree.layoutPdf($d, taggedOpts());
}

func layoutWith(d as doctree.Node, o as doctree.PdfOptions) {
    doctree.layoutPdf($d, $o);
}

# What PDF/UA does not allow is refused before the layout.
func testTaggedRefusals() {
    def noAlt as doctree.Node init tdoc([head(1, "A"), node("paragraph", [img("", "p.png")])]);
    testing.assertThrowsArgs("layoutTagged", [$noAlt], "doctree");
    def bad as doctree.Node init img("A", "p.png");
    $bad.attrs = {"decorative": "true"};
    testing.assertThrowsArgs(
        "layoutTagged",
        [tdoc([head(1, "A"), node("paragraph", [$bad])])],
        "doctree");
    $bad.attrs = {"decorative": "yes"};
    testing.assertThrowsArgs(
        "layoutTagged",
        [tdoc([head(1, "A"), node("paragraph", [$bad])])],
        "doctree");
    testing.assertThrowsArgs("layoutTagged", [tdoc([head(2, "A")])], "doctree");
    testing.assertThrowsArgs("layoutTagged", [tdoc([head(1, "A"), head(3, "B")])], "doctree");
    def noLang as doctree.Node init tdoc([head(1, "A")]);
    $noLang.meta.lang = "";
    testing.assertThrowsArgs("layoutTagged", [$noLang], "doctree");
    def noTitle as doctree.Node init tdoc([head(1, "A")]);
    $noTitle.meta.title = "";
    testing.assertThrowsArgs("layoutTagged", [$noTitle], "doctree");
    # Every font embedded: a standard-14 font is refused, tagged or PDF/A.
    def std as doctree.PdfOptions init doctree.pdfDefaults();
    $std.tagged = true;
    testing.assertThrowsArgs("layoutWith", [tdoc([head(1, "A")]), $std], "doctree");
    $std.tagged = false;
    $std.pdfa = "2b";
    testing.assertThrowsArgs("layoutWith", [tdoc([head(1, "A")]), $std], "doctree");
    $std.pdfa = "1b";
    testing.assertThrowsArgs("layoutWith", [tdoc([head(1, "A")]), $std], "doctree");
    # Untagged, the same trees lay out as before.
    def o as doctree.PdfOptions init taggedOpts();
    $o.tagged = false;
    testing.assertEqual(len(doctree.layoutPdf($noAlt, $o).doc.pages), 1);
}

# --- the pdf module's structure, claims and labels ---

func mcPage() as pdf.Page {
    def pg as pdf.Page init pdf.beginTag(pdf.page(100, 100), "P", 0);
    $pg = pdf.text($pg, 10, 10, "Helvetica", 10, "x");
    return pdf.endTag($pg);
}

func structDoc(kids as list of pdf.StructKid) as pdf.Document {
    def d as pdf.Document init pdf.addPage(pdf.document(), mcPage());
    def elems as list of pdf.StructElem init [
        pdf.StructElem{tag: "Document", alt: "", id: "", lang: "", attrs: {}},
        pdf.StructElem{tag: "P", alt: "", id: "", lang: "", attrs: {}}
    ];
    return pdf.structure($d, $elems, $kids);
}

func renderDocOf(kids as list of pdf.StructKid) {
    pdf.render(structDoc($kids));
}

func structureOf(elems as list of pdf.StructElem, kids as list of pdf.StructKid) {
    pdf.structure(pdf.document(), $elems, $kids);
}

# structure checks the tree; render checks it against the pages.
func testPdfStructureRefusals() {
    def ok as list of pdf.StructKid init [
        pdf.StructKid{elem: 0, kind: "elem", ref: 1, page: 0},
        pdf.StructKid{elem: 1, kind: "mcid", ref: 0, page: 0}
    ];
    def out as bytes init pdf.render(structDoc($ok));
    testing.assertTrue(contains($out, "/K [<< /Type /MCR /Pg 3 0 R /MCID 0 >>]"));
    def p as pdf.StructElem init pdf.StructElem{tag: "P", alt: "", id: "", lang: "", attrs: {}};
    def bogus as pdf.StructElem init $p;
    $bogus.tag = "Paragraph";
    testing.assertThrowsArgs("structureOf", [[$bogus], []], "pdf");
    def attr as pdf.StructElem init $p;
    $attr.attrs = {"Scope": "Diagonal"};
    testing.assertThrowsArgs("structureOf", [[$attr], []], "pdf");
    $attr.attrs = {"Colour": "Red"};
    testing.assertThrowsArgs("structureOf", [[$attr], []], "pdf");
    def lang as pdf.StructElem init $p;
    $lang.lang = "en_US";
    testing.assertThrowsArgs("structureOf", [[$lang], []], "pdf");
    # A child before its parent, two parents, an unknown kind.
    testing.assertThrowsArgs(
        "structureOf",
        [[$p, $p], [pdf.StructKid{elem: 1, kind: "elem", ref: 0, page: 0}]],
        "pdf");
    testing.assertThrowsArgs(
        "structureOf",
        [
            [$p, $p, $p],
            [
                pdf.StructKid{elem: 0, kind: "elem", ref: 2, page: 0},
                pdf.StructKid{elem: 1, kind: "elem", ref: 2, page: 0}
            ]
        ],
        "pdf");
    testing.assertThrowsArgs(
        "structureOf",
        [[$p], [pdf.StructKid{elem: 0, kind: "text", ref: 0, page: 0}]],
        "pdf");
    # An MCID unclaimed, claimed twice, claimed but not begun.
    testing.assertThrowsArgs("renderDocOf", [[$ok[0]]], "pdf");
    testing.assertThrowsArgs(
        "renderDocOf",
        [[$ok[0], $ok[1], pdf.StructKid{elem: 0, kind: "mcid", ref: 0, page: 0}]],
        "pdf");
    testing.assertThrowsArgs(
        "renderDocOf",
        [[$ok[0], $ok[1], pdf.StructKid{elem: 1, kind: "mcid", ref: 1, page: 0}]],
        "pdf");
    testing.assertThrowsArgs("beginBad", [], "pdf");
}

func beginBad() {
    pdf.beginTag(pdf.page(10, 10), "Bogus", 0);
}

func renderWithLink() {
    def pg as pdf.Page init pdf.link(mcPage(), 0, 0, 5, 5, "https://e.example/");
    def d as pdf.Document init pdf.addPage(pdf.document(), $pg);
    def elems as list of pdf.StructElem init [
        pdf.StructElem{tag: "P", alt: "", id: "", lang: "", attrs: {}}
    ];
    pdf.render(pdf.structure($d, $elems, [pdf.StructKid{elem: 0, kind: "mcid", ref: 0, page: 0}]));
}

func renderClaim(ua as bool, a as string, title as bool, lang as string) {
    def d as pdf.Document init pdf.addPage(pdf.document(), pdf.page(100, 100));
    if ($title) {
        $d = pdf.info($d, "Title", "T");
    }
    $d = pdf.setLang($d, $lang);
    pdf.render(pdf.conformance($d, $ua, $a));
}

func taggedFooterLink() {
    def l as pdf.PageLabel init pdf.pageLabel();
    $l.right = "x";
    $l.rightUri = "https://e.example/";
    pdf.render(pdf.setFooter(
        structDoc([
            pdf.StructKid{elem: 0, kind: "elem", ref: 1, page: 0},
            pdf.StructKid{elem: 1, kind: "mcid", ref: 0, page: 0}
        ]),
        $l));
}

func setLangBad() {
    pdf.setLang(pdf.document(), "not a tag");
}

func conformanceBad() {
    pdf.conformance(pdf.document(), false, "3u");
}

# An unclaimed link, a footer link in a tagged document and the claims'
# requirements are refused.
func testPdfClaimRefusals() {
    testing.assertThrowsArgs("renderWithLink", [], "pdf");
    testing.assertThrowsArgs("taggedFooterLink", [], "pdf");
    testing.assertThrowsArgs("setLangBad", [], "pdf");
    testing.assertThrowsArgs("conformanceBad", [], "pdf");
    # PDF/UA: no structure; PDF/A: fine without it.
    testing.assertThrowsArgs("renderClaim", [true, "", true, "en"], "pdf");
    renderClaim(false, "2b", false, "");
}

# A PDF date in Info reaches the XMP form PDF/A needs; a malformed one is
# refused; text is escaped for XML.
func testXmpDates() {
    def d as pdf.Document init pdf.addPage(pdf.document(), pdf.page(100, 100));
    $d = pdf.info($d, "CreationDate", "D:20261210120000+01'00'");
    $d = pdf.info($d, "Title", "A & <B>");
    def out as bytes init pdf.render(pdf.conformance($d, false, "2b"));
    testing.assertTrue(
        contains($out, "<xmp:CreateDate>2026-12-10T12:00:00+01:00</xmp:CreateDate>"));
    testing.assertTrue(contains($out, ">A &amp; &lt;B&gt;</rdf:li>"));
    testing.assertThrowsArgs("badDate", [], "pdf");
}

func badDate() {
    def d as pdf.Document init pdf.addPage(pdf.document(), pdf.page(100, 100));
    $d = pdf.info($d, "ModDate", "yesterday");
    pdf.render(pdf.conformance($d, false, "2b"));
}

# PDF/A refuses a standard-14 font, in a footer too, and takes a footer in an
# embedded font; a tagged document's footer is a pagination artifact.
func testPdfaFonts() {
    def f as pdf.LoadedFont init pdf.loadFont("Fix", encoding.fromText("base64", TTF));
    def pg as pdf.Page init pdf.textUnicode(pdf.page(100, 100), 10, 10, $f, 10, "ABC");
    def d as pdf.Document init pdf.addFont(pdf.addPage(pdf.document(), $pg), $f);
    $d = pdf.conformance($d, false, "2b");
    def l as pdf.PageLabel init pdf.pageLabel();
    $l.right = "ABC";
    $l.font = "Fix";
    testing.assertTrue(len(pdf.render(pdf.setFooter($d, $l))) > 0);
    $l.font = "Helvetica";
    testing.assertThrowsArgs("renderDoc", [pdf.setFooter($d, $l)], "pdf");
    $l.font = "Nope";
    testing.assertThrowsArgs("renderDoc", [pdf.setFooter($d, $l)], "pdf");
    # A tagged document's footer is a pagination artifact.
    def t as pdf.Document init structDoc([
        pdf.StructKid{elem: 0, kind: "elem", ref: 1, page: 0},
        pdf.StructKid{elem: 1, kind: "mcid", ref: 0, page: 0}
    ]);
    $l.font = "Helvetica";
    def out as bytes init pdf.render(pdf.setFooter($t, $l));
    testing.assertTrue(contains($out, "/StructTreeRoot"));
}

# PDF/A's sRGB output intent takes no CMYK picture.
func testPdfaRefusesCmyk() {
    def img as pdf.Image init pdf.loadImage("Pic", encoding.fromText("base64", PNG));
    $img.colorSpace = "/DeviceCMYK";
    def d as pdf.Document init pdf.addImage(pdf.addPage(pdf.document(), pdf.page(10, 10)), $img);
    testing.assertThrowsArgs("renderDoc", [pdf.conformance($d, false, "2b")], "pdf");
}

# --- text and layout -------------------------------------------------

# drawn is the text each page draws, one entry per `Tj`, in order.
func drawn(t as doctree.Node, o as doctree.PdfOptions) as list of string {
    def out as list of string init [];
    for (def p in doctree.layoutPdf($t, $o).doc.pages) {
        for (def m in regex.findAll('\(([^)]*)\) Tj', $p.content)) {
            $out[] = $m.groups[0];
        }
    }
    return $out;
}

func fromHtml(src as string) as doctree.Node {
    return doctree.fromHtml(html.parse($src));
}

# The line ends of HTML source are spaces, in every place text is set.
func testHtmlSourceLinesAreSpaces() {
    testing.assertEqual(
        drawn(fromHtml("<p>one \n two</p><p>three\nfour\n    five</p>"), doctree.pdfDefaults()),
        ["one", "two", "three", "four", "five"]);
    testing.assertEqual(
        drawn(fromHtml("<h1>Big\n  title</h1>"), doctree.pdfDefaults()),
        ["Big title"]);
    testing.assertEqual(
        drawn(fromHtml("<table><tr><td>a\n   b</td></tr></table>"), doctree.pdfDefaults()),
        ["a b"]);
}

# A break inside a styled run ends the line; in a heading it is a space.
func testLineBreakInStyledRun() {
    def y as list of string init [];
    def t as doctree.Node init markdown.parse("**aaa\\\nbbb**\n");
    testing.assertEqual(drawn($t, doctree.pdfDefaults()), ["aaa", "bbb"]);
    def page as string init doctree.layoutPdf($t).doc.pages[0].content;
    for (def m in regex.findAll('\n[0-9]+ ([0-9]+) Td', $page)) {
        $y[] = $m.groups[0];
    }
    testing.assertNotEqual($y[0], $y[1]);
    testing.assertEqual(drawn(fromHtml("<h1><b>a<br>b</b></h1>"), doctree.pdfDefaults()), ["a b"]);
}

func testListInCellKeepsItemsApart() {
    testing.assertEqual(
        drawn(
            fromHtml("<table><tr><td><ul><li>i1</li><li>i2</li></ul></td></tr></table>"),
            doctree.pdfDefaults()),
        ["i1 i2"]);
}

func testTextAfterNestedListStaysAfterIt() {
    testing.assertEqual(
        drawn(fromHtml("<ul><li>aa<ul><li>bb</li></ul>tail</li></ul>"), doctree.pdfDefaults()),
        ["-", "aa", "-", "bb", "tail"]);
}

# A code block taller than a page has one panel, which ends with the first page.
func testCodePanelFitsThePage() {
    def o as doctree.PdfOptions init doctree.pdfDefaults();
    $o.codeFill = doctree.gray(240);
    def code as doctree.Node init node("code", []);
    $code.text = strings.replicate("x\n", 120);
    def pages as list of pdf.Page init doctree.layoutPdf(node("document", [$code]), $o).doc.pages;
    # From 4 pt above the text column (page 792, margin 54) to 4 pt below it.
    testing.assertContains($pages[0].content, "51 50 510 692 re\n");
    for (def p in $pages[1..]) {
        testing.assertFalse(strings.contains($p.content, " re\n"));
    }
    $code.text = "x\ny";
    testing.assertContains(
        doctree.layoutPdf(node("document", [$code]), $o).doc.pages[0].content,
        " re\n");
}

func testSmallImagesHaveASize() {
    def img as doctree.Node init node("image", []);
    $img.url = "u";
    def t as doctree.Node init node("document", [node("paragraph", [$img])]);
    def want as map of string to string init {
        "1x1": "1 0 0 1 54 ",
        "10000x1": "504 0 0 1 54 ",
        "1x10000": "1 0 0 684 54 "
    };
    for (def size in $want) {
        def wh as list of string init strings.split($size, "x");
        def i as pdf.Image;
        $i.width = convert.toInt($wh[0]);
        $i.height = convert.toInt($wh[1]);
        def o as doctree.PdfOptions init doctree.pdfDefaults();
        $o.images = {"u": $i};
        testing.assertContains(doctree.layoutPdf($t, $o).doc.pages[0].content, $want[$size]);
    }
}

# Each line of a link is an annotation that carries the Link element's
# alternative text, so a long link's is cut at a word.
func testTaggedLongLinkAltIsBounded() {
    def l as doctree.Node init node(
        "link",
        [txt(strings.trim(strings.replicate("AB CA BC ", 1000)))]);
    $l.url = "https://e.example/";
    def res as doctree.PdfResult init doctree.layoutPdf(
        tdoc([head(1, "A"), node("paragraph", [$l])]),
        taggedOpts());
    def alts as int init 0;
    for (def e in $res.doc.structure) {
        if ($e.tag == "Link") {
            $alts = $alts + 1;
            testing.assertTrue(len($e.alt) > 280 and len($e.alt) < 310);
            testing.assertTrue(strings.startsWith($e.alt, "AB CA BC AB "));
            testing.assertTrue(regex.matches('(AB|CA|BC) \x{2026}$', $e.alt));
        }
    }
    testing.assertEqual($alts, 1);
    testing.assertTrue(len(pdf.render($res.doc)) < 300000);
}

func testInlineRootIsLaidOut() {
    def o as doctree.PdfOptions;
    def res as doctree.PdfResult init doctree.layoutPdf(txt("hi"), $o);
    testing.assertTrue(strings.contains($res.doc.pages[0].content, "hi"));
}
