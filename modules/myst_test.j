# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# myst_test.j - white-box tests for myst.j. Run with:
#
#     jennifer test modules/myst_test.j
#
# The overlay splices myst.j (and its included myst_directives.inc.j) in front
# of this file, so the tests reach private helpers (preprocess, inlineMath,
# readDirective, ...) by bare identifier, next to the exported surface. MyST
# sources are raw '...' strings: their braces must not interpolate.
use testing;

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

func opts() {
    def o as Options;
    return $o;
}

# --- the pre-pass ---

func testColonFenceBecomesBacktickFence() {
    def out as string init preprocess(':::{note} Title
body
:::', 1, opts(), 0).text;
    testing.assertContains($out, '```{note} Title');
    testing.assertContains($out, "body");
}

func testCommentsBreaksAndFrontMatter() {
    def src as string init '---
title: Doc
---
% a comment
One.

+++

Two.';
    testing.assertEqual(h($src), "<p>One.</p><hr><p>Two.</p>");
    testing.assertEqual(frontMatter($src), "title: Doc");
    testing.assertEqual(frontMatter("no front matter"), "");
}

func testInlineMathRules() {
    def math as string init "<span class=\"math\">\\(";
    testing.assertEqual(h('a $x^2$ b'), "<p>a " + $math + "x^2\\)</span> b</p>");
    testing.assertEqual(h('costs $5 and $10'), "<p>costs $5 and $10</p>");
    testing.assertEqual(h('`$x$` stays'), "<p><code>$x$</code> stays</p>");
    testing.assertEqual(h('escaped \$x\$'), "<p>escaped $x$</p>");
    testing.assertEqual(h('tick $a`b$'), "<p>tick " + $math + "a`b\\)</span></p>");
}

# A `$` in code, raw HTML or a URL is no maths, wherever the block stands.
func testDollarsStayInCodeAndUrls() {
    testing.assertEqual(
        h("x\n\n    a = $x$ + $y$\n"),
        "<p>x</p><pre><code>a = $x$ + $y$</code></pre>");
    testing.assertEqual(
        h("> ```\n> echo $a$ b\n> ```"),
        "<blockquote><pre><code>echo $a$ b</code></pre></blockquote>");
    testing.assertEqual(h("`a\n$b$ c`"), "<p><code>a $b$ c</code></p>");
    testing.assertEqual(h('[t](/$a$b)'), '<p><a href="/$a$b">t</a></p>');
    testing.assertEqual(
        h("<pre>\n$a$\n% b\n\n+++\n</pre>\n% c\n\nd"),
        "&lt;pre&gt;\n$a$\n% b\n\n+++\n&lt;/pre&gt;<p>d</p>");
    testing.assertEqual(h("- <!-- a\n\nb\n% c\n\nd"), h("- <!-- a\n\nb\n\nd"));
}

func testDollarMathCanBeOff() {
    def o as Options init opts();
    $o.noDollarMath = true;
    testing.assertEqual(toHtml('a $x$ b', $o), "<p>a $x$ b</p>");
}

func testColonFenceCanBeOff() {
    def o as Options init opts();
    $o.noColonFence = true;
    testing.assertContains(toHtml(':::{note}
x
:::', $o), '<p>:::{note} x :::</p>');
}

# --- directives ---

func testAdmonitions() {
    testing.assertEqual(
        h('```{note}
Mind the *gap*.
```'),
        "<div class=\"admonition admonition-note\"><p class=\"admonition-title\">Note</p>" +
            "<p>Mind the <em>gap</em>.</p></div>");
    for (def kind in ADMONITIONS) {
        testing.assertContains(h('```{' + $kind + '}
x
```'), "admonition-" + $kind);
    }
    testing.assertEqual(
        h('```{admonition} My title
:class: dropdown

Body.
```'),
        "<div class=\"admonition admonition-my-title dropdown\"><p " +
            "class=\"admonition-title\">My title</p>" +
            "<p>Body.</p></div>");
    # A specific admonition's argument starts its content.
    testing.assertContains(h('```{tip} Do this.
```'), "<p>Do this.</p>");
}

func testNestedColonFences() {
    testing.assertEqual(
        h('::::{important}
Outer.

:::{tip}
Inner *tip*.
:::
::::'),
        "<div class=\"admonition admonition-important\"><p class=\"admonition-title\">" +
            "Important</p><p>Outer.</p>" +
            "<div class=\"admonition admonition-tip\"><p class=\"admonition-title\">Tip</p><p>" +
            "Inner <em>tip</em>.</p>" +
            "</div></div>");
}

func testYamlOptionsBlock() {
    def d as Directive init readDirective(markdown.parse('```{figure} a.png
---
name: fig
alt: "Alt text"
---
Caption.
```').children[0]);
    testing.assertEqual($d.options["name"], "fig");
    testing.assertEqual($d.options["alt"], "Alt text");
    testing.assertEqual(trimmedContent($d.content), ["Caption."]);
}

func testCodeAndMath() {
    testing.assertEqual(
        h('```{code-block} Python
:linenos:

def f():
    return 1
```'),
        "<pre><code class=\"language-python\">def f():\n    return 1</code></pre>");
    testing.assertEqual(
        h('$$
x = 1
$$ (eq-one)

See {eq}`eq-one`.'),
        "<div id=\"eq-one\" class=\"math\">\\[x = 1\\]</div><p>See <a href=\"#eq-one\">" +
            "(eq-one)</a>.</p>");
    testing.assertEqual(h('Inline $a^2$.'), "<p>Inline <span class=\"math\">\\(a^2\\)</span>.</p>");
}

func testImageAndFigure() {
    testing.assertEqual(
        h('```{image} pic.png
:alt: A picture
:width: 100
:align: center
```'),
        "<p><img src=\"pic.png\" alt=\"A picture\" class=\"align-center\" width=\"100\"></p>");
    testing.assertEqual(
        h('```{figure} img.png
:name: fig-one

The *caption*.

Legend.
```

See {numref}`fig-one`.'),
        "<figure id=\"fig-one\"><img src=\"img.png\" alt=\"img.png\"><figcaption><p>The <em>" +
            "caption</em>.</p>" +
            "<div class=\"legend\"><p>Legend.</p></div></figcaption></figure><p>See <a " +
            "href=\"#fig-one\">The caption.</a>.</p>");
}

func testTables() {
    testing.assertEqual(
        h('```{list-table} Frozen
:header-rows: 1

* - Treat
  - Qty
* - Albatross
  - 2.99
```'),
        "<table><caption>Frozen</caption><thead><tr><th>Treat</th><th>Qty</th></tr></thead>" +
            "<tbody><tr><td>Albatross</td><td>2.99</td></tr></tbody></table>");
    testing.assertEqual(
        h('```{table} Caption
:name: tbl

| a | b |
|---|---|
| 1 | 2 |
```

{ref}`tbl`'),
        "<table id=\"tbl\"><caption>Caption</caption><thead><tr><th>a</th><th>b</th></tr></thead>" +
            "<tbody><tr><td>1</td><td>2</td></tr></tbody></table><p><a href=\"#tbl\">" +
            "Caption</a></p>");
    testing.assertEqual(
        h('```{csv-table} Prices
:header: "Treat", "Price"

"Crunchy, Frog", *1.49*
```'),
        "<table><caption>Prices</caption><thead><tr><th>Treat</th><th>Price</th></tr></thead>" +
            "<tbody><tr><td>Crunchy, Frog</td><td><em>1.49</em></td></tr></tbody></table>");
}

func testListTableMustBeUniform() {
    testing.assertEqual(
        diagsOf('```{list-table}
* - a
  - b
* - c
```'),
        [
            "error 1: The \"list-table\" directive needs a uniform two-level bullet list. " +
                "Its rows have different numbers of cells."
        ]);
}

func testEvalRst() {
    testing.assertEqual(
        h('```{eval-rst}
.. note:: From *rST*.
```'),
        "<div class=\"admonition admonition-note\"><p class=\"admonition-title\">Note</p><p>From " +
            "<em>rST</em>.</p></div>");
    testing.assertEqual(
        diagsOf('Intro.

```{eval-rst}
see nowhere_
```'),
        ["error 4: eval-rst: Unknown target name: \"nowhere\"."]);
}

func testRawIsGated() {
    def src as string init '```{raw} html
<b>hi</b>
```';
    testing.assertEqual(h($src), "&lt;b&gt;hi&lt;/b&gt;");
    def o as Options init opts();
    $o.allowRawHtml = true;
    testing.assertEqual(toHtml($src, $o), "<b>hi</b>");
}

func testContents() {
    testing.assertEqual(
        h('# Doc

```{contents}
:depth: 1
```

## A

## B'),
        "<h1 id=\"doc\">Doc</h1><nav class=\"toc\" role=\"doc-toc\"><p class=\"toc-title\">" +
            "Contents</p>" +
            "<ul><li><a href=\"#doc\">Doc</a></li></ul></nav><h2 id=\"a\">A</h2><h2 " +
            "id=\"b\">B</h2>");
}

func testUnknownDirectivesAndFilesAreReported() {
    testing.assertEqual(
        h('```{frobnicate}
x
```'),
        '<pre class="literal-block"><code>```{frobnicate}' + "\nx\n```</code></pre>");
    testing.assertEqual(
        diagsOf('Text.

```{frobnicate}
x
```'),
        ["error 3: Unknown directive type \"frobnicate\"."]);
    testing.assertEqual(
        diagsOf('```{include} ../README.md
```'),
        ["error 1: The \"include\" directive is not supported (myst reads no files)."]);
    testing.assertEqual(
        diagsOf('```{note}
:bogus: 1

x
```'),
        ["error 1: Unknown option \"bogus\" for the \"note\" directive; ignored."]);
}

# --- roles, targets and references ---

func testRoles() {
    testing.assertEqual(
        h('H{sub}`2`O, mc{sup}`2`, {abbr}`CSS (Cascading Style Sheets)`, {kbd}`Ctrl+C`, {pep}`8`,' +
            ' {rfc}`2119`.'),
        "<p>H<sub>2</sub>O, mc<sup>2</sup>, <abbr title=\"Cascading Style Sheets\">CSS</abbr>, " +
            "<code class=\"kbd\">Ctrl+C</code>, <a href=\"https://peps.python.org/pep-0008/\">" +
            "PEP 8</a>, " +
            "<a href=\"https://datatracker.ietf.org/doc/html/rfc2119\">RFC 2119</a>.</p>");
    testing.assertEqual(
        h('{emphasis}`a` {strong}`b` {literal}`c`'),
        "<p><em>a</em> <strong>b</strong> <code>c</code></p>");
}

func testUnknownRoleIsKeptAndReported() {
    # Kept as its source text, backticks and all.
    testing.assertEqual(h('x {bogus}`y`'), '<p>x {bogus}`y`</p>');
    testing.assertEqual(
        diagsOf('x {bogus}`y`'),
        ["warning 1: Unknown role \"bogus\"; kept as text."]);
}

func testTargetsAndReferences() {
    def src as string init '(sec-intro)=
# Introduction

See {ref}`sec-intro`, {ref}`the intro <sec-intro>` and [a link](#sec-intro).';
    testing.assertEqual(
        h($src),
        "<h1 id=\"sec-intro\">Introduction</h1><p>See <a href=\"#sec-intro\">Introduction</a>, " +
            "<a href=\"#sec-intro\">the intro</a> and <a href=\"#sec-intro\">a link</a>.</p>");
    testing.assertEqual(diagsOf($src), []);
}

func testUnknownReferenceTarget() {
    def src as string init 'Para.

See {ref}`nope`.';
    testing.assertEqual(h($src), "<p>Para.</p><p>See nope.</p>");
    testing.assertEqual(diagsOf($src), ['warning 3: Unknown target "nope" in a {ref} reference.']);
}

func testDocRoleLinks() {
    testing.assertEqual(
        h('{doc}`Guide <guide/intro>`'),
        "<p><a href=\"guide/intro\">Guide</a></p>");
}

# --- everything markdown reads still works ---

func testMarkdownExtensionsPassThrough() {
    testing.assertContains(
        h('Text[^1].

[^1]: The *note*.'),
        "<aside id=\"fn-1\" class=\"footnote\"");
    testing.assertEqual(h('Term
: Definition'), "<dl><dt>Term</dt><dd>Definition</dd></dl>");
    testing.assertEqual(
        h('| a |
| - |
| 1 |'),
        "<table><thead><tr><th>a</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>");
}

func testDirectiveInsideListItem() {
    testing.assertEqual(
        h('- item

  ```{note}
  inside
  ```'),
        "<ul><li><p>item</p><div class=\"admonition admonition-note\"><p " +
            "class=\"admonition-title\">Note</p>" +
            "<p>inside</p></div></li></ul>");
}

# --- strictness, limits, other renderers ---

func strictFails() {
    def o as Options init opts();
    $o.strict = true;
    parse('x {bogus}`y`', $o);
}

func testStrictThrows() {
    testing.assertThrows("strictFails", "myst");
}

func deepDirectives() {
    def src as string init "";
    for (def k in 0..60) {
        $src = $src + strings.replicate(":", 70 - $k) + '{note}' + "\n";
    }
    $src = $src + "x\n";
    for (def k in 0..60) {
        $src = $src + strings.replicate(":", 11 + $k) + "\n";
    }
    return parse($src);
}

func testDeepNestingIsALimitError() {
    testing.assertThrows("deepDirectives", "limit");
}

# One wide row pads every short row after it: 3000 x 3001 cells from 9 KB.
func paddedCsvTable() {
    return parse('```{csv-table}' + "\n" + strings.replicate(",", 3000) + "\n" +
        strings.replicate("a\n", 3000) + "```\n");
}

func testPaddedCsvTableIsALimitError() {
    testing.assertThrows("paddedCsvTable", "limit");
}

# csvTableOf is a csv-table of `rows` rows of `cols` cells, all but the first
# empty (an empty cell is cheap to render).
func csvTableOf(rows as int, cols as int) {
    def row as string init "a" + strings.replicate(",", $cols - 1) + "\n";
    return '```{csv-table}' + "\n" + strings.replicate($row, $rows) + "```\n";
}

func csvTableOverCap() {
    return parse(csvTableOf(177, 113));
}

# MAX_TABLE_CELLS is the most a table may have: 200 x 100 = 20,000 cells
# parse, 177 x 113 = 20,001 are kind "limit".
func testCsvTableCellCapIsExact() {
    testing.assertEqual(MAX_TABLE_CELLS, 20000);
    def t as list of doctree.Node init doctree.findAll(parse(csvTableOf(200, 100)), "table/row");
    testing.assertEqual(len($t), 200);
    testing.assertThrows("csvTableOverCap", "limit");
}

func testAnsiAndPdf() {
    def src as string init '```{note}
n
```

| a | b |
|---|---|
| 1 | 2 |';
    testing.assertContains(toAnsi($src), "Note");
    testing.assertTrue(len(doctree.renderPdf(parse($src), doctree.pdfDefaults())) > 500);
    testing.assertEqual(toXhtml('---
title: x
---
a\
b'), "<p>a<br />b</p>");
}

# --- fence recognition ---

# A backtick line whose info string holds a backtick is a code span, not a
# fence: the lines after it are still
# read as MyST.
func testBacktickInInfoStringIsNotAFence() {
    def out as string init h('```{x}y```

% a comment

:::{note}
hi
:::
');
    testing.assertFalse(strings.contains($out, "\uE001"));
    testing.assertFalse(strings.contains($out, "a comment"));
    testing.assertContains($out, '<p><code>{x}y</code></p>');
    testing.assertContains($out, "admonition-note");
}

# A fence line indented four or more columns is indented code (or paragraph
# text), so it opens no fence that would swallow the rest of the document.
func testIndentedFenceLineIsCode() {
    def out as string init h('text

    ```{note}
    code

% c
');
    testing.assertFalse(strings.contains($out, "\uE001"));
    testing.assertFalse(strings.contains($out, "% c"));
    testing.assertContains($out, '<pre><code>```{note}');
}

# Indent counts from the innermost list item's content, so a directive nested
# in list items is still one.
func testFenceInNestedListItem() {
    def out as string init h('- a
  - b

    ```{note}
    nested
    ```

1. x

   :::{tip}
   t
   :::
');
    testing.assertContains($out, "admonition-note");
    testing.assertContains($out, "admonition-tip");
}

# Fences longer than a regex repeat count may be (1000) still close.
func testVeryLongFencesClose() {
    def f as string init strings.replicate("`", 1001);
    testing.assertEqual(h($f + "\ncode\n" + $f + "\n"), "<pre><code>code</code></pre>");
    def c as string init strings.replicate(":", 1001);
    testing.assertContains(h($c + '{note}' + "\nx\n" + $c + "\n"), "admonition-note");
}

func overSourceCap() {
    return parse(strings.replicate("a", MAX_SOURCE + 1));
}

# A source over MAX_SOURCE characters is refused before it is parsed.
func testSourceCapThrows() {
    testing.assertEqual(MAX_SOURCE, 2097152);
    testing.assertThrows("overSourceCap", "limit");
}

# 1990 rows of 100 empty cells: about 201,100 nodes, over markdown's budget,
# which myst inherits through markdown.parse.
func overNodeBudget() {
    return parse(strings.replicate("|h", 100) + "|\n" + strings.replicate("|-", 100) + "|\n" +
        strings.replicate(strings.replicate("|", 101) + "\n", 1990));
}

func testNodeBudgetIsALimitError() {
    testing.assertThrows("overNodeBudget", "limit");
}

# MyST reads Markdown attribute lists through markdown.parse, so a bad `align`
# is refused there too.
func mystBadAlign() {
    parse('## H {align=middle}' + "\n");
}

func testAttributeAlignChecked() {
    testing.assertThrows("mystBadAlign", "markdown");
}

# {pep} and {rfc} check their number as rST's roles do: an invalid one is an
# error diagnostic and the role is kept as text.
func testPepRfcAreValidated() {
    testing.assertEqual(
        diagsOf('See {pep}`eight` and {rfc}`0`.'),
        [
            "error 1: PEP number must be a number from 0 to 9999; \"eight\" is invalid.",
            "error 1: RFC number must be a number from 1 to 99999; \"0\" is invalid."
        ]);
    testing.assertEqual(h('{pep}`x`'), '<p>{pep}`x`</p>');
    testing.assertEqual(
        h('{rfc}`2822#section-3`'),
        "<p><a href=\"https://datatracker.ietf.org/doc/html/rfc2822#section-3\">RFC 2822</a></p>");
}

# An image or figure's width, height, scale and align are checked as docutils
# checks them; a bad value is an error and the directive is kept as code.
func testImageOptionValues() {
    testing.assertEqual(
        diagsOf('```{image} a.png
:width: 50%
:height: 3em
:scale: 50
:align: left
```'),
        ["warning 1: The \"image\" directive's :scale: is not applied; give a :width:."]);
    testing.assertEqual(
        diagsOf('```{image} a.png
:width: big
```'),
        [
            "error 1: The \"image\" directive's :width: must be a length or a percentage;" +
                " \"big\" is invalid."
        ]);
    testing.assertEqual(
        diagsOf('```{figure} a.png
:align: bottom
```'),
        [
            "error 1: The \"figure\" directive's :align: must be \"left\", \"center\" " +
                "or \"right\"; \"bottom\" is invalid."
        ]);
    testing.assertEqual(
        diagsOf('```{figure} a.png
:height: 10%
:scale: x
```'),
        ["error 1: The \"figure\" directive's :height: must be a length; \"10%\" is invalid."]);
    testing.assertEqual(
        diagsOf('```{image} a.png
:scale: 1.5
```'),
        [
            "error 1: The \"image\" directive's :scale: must be a non-negative whole percentage;" +
                " \"1.5\" is invalid."
        ]);
}

# The csv-table cap names the module, like every other myst limit.
func testCsvTableCapMessage() {
    try {
        csvTableOverCap();
        throw Error{kind: "missed", message: "a table over the cap"};
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        testing.assertEqual($e.message, "myst: table too large (over 20000 cells)");
    }
}

# eval-rst reports the problems of the parse it renders: with no title
# promotion, seven section levels clamp at six, which a promoted title and
# subtitle would have absorbed.
func testEvalRstDiagnosticsMatchItsParse() {
    def body as string init "";
    def marks as list of string init ["=", "-", "~", "^", "\"", "+", "*"];
    for (def k in 0..7) {
        $body = $body + "S{$k}\n" + strings.replicate($marks[$k], 2) + "\n\n";
    }
    testing.assertEqual(
        diagsOf('```{eval-rst}' + "\n" + $body + "```\n"),
        [
            "warning 20: eval-rst: Sections nest deeper than 6 heading levels; deeper ones render " +
                "at level 6."
        ]);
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
        "---\ntitle: T\n---\n# Title\n\nSome *emphasis* and \{abbr\}`HTML (HyperText)`.\n",
        "```\{note\}\nAn admonition.\n```\n\n```\{code-block\} python\nx = 1\n```\n",
        "(target)=\n## Section\n\nSee \{ref\}`target` and \{math\}`x^2`.\n",
        "- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"
    ];
    for (def src in $docs) {
        normalForm(parse($src));
    }
}

# --- maths and underline (M31.3) ---

# kindsOf lists the kinds of a document's blocks and of their children.
func kindsOf(doc as doctree.Node) {
    def out as list of string init [];
    for (def b in $doc.children) {
        $out[] = $b.kind;
        for (def c in $b.children) {
            $out[] = "  " + $c.kind;
        }
    }
    return $out;
}

# Dollar maths, the role and the directive read into the maths kinds, the
# TeX source as written.
func testMathReadsIntoMathKinds() {
    def doc as doctree.Node init parse('Let $a_1$ and {math}`\frac{1}{2}` and $$b$$.

$$
x = \alpha
$$

```{math}
:label: eq-two
y
```');
    testing.assertEqual(
        kindsOf($doc),
        [
            "paragraph",
            "  text",
            "  math_inline",
            "  text",
            "  math_inline",
            "  text",
            "  math_inline",
            "  text",
            "math",
            "math"
        ]);
    testing.assertEqual($doc.children[0].children[1].text, "a_1");
    testing.assertEqual($doc.children[0].children[3].text, '\frac{1}{2}');
    testing.assertEqual($doc.children[1].text, 'x = \alpha');
    testing.assertEqual($doc.children[2].text, "y");
    testing.assertEqual($doc.children[2].attrs, {"id": "eq-two"});
    def o as Options init opts();
    $o.noDollarMath = true;
    testing.assertEqual(kindsOf(parse('Let $a$ cost.', $o)), ["paragraph", "  text"]);
}

# --- toc and ref (M31.25) ---
use json;

# `{contents}` over the whole document is a toc, its depth counted from the
# first heading's level; `:local:` keeps the topic of links it was.
func testContentsIsAToc() {
    def doc as doctree.Node init parse('## Doc

```{contents} In here
:depth: 2
:class: side
```

### A

#### B');
    def toc as doctree.Node init $doc.children[1];
    testing.assertEqual($toc.kind, "toc");
    testing.assertEqual($toc.title, "In here");
    testing.assertEqual($toc.attrs, {"class": "side", "depth": "3"});
    testing.assertEqual(
        h('# A

```{contents}
```

## B'),
        "<h1 id=\"a\">A</h1><nav class=\"toc\" role=\"doc-toc\">" +
            "<p class=\"toc-title\">Contents</p><ul><li><a href=\"#a\">A</a><ul>" +
            "<li><a href=\"#b\">B</a></li></ul></li></ul></nav><h2 id=\"b\">B</h2>");
    def local as doctree.Node init parse('# A

```{contents}
:local:
```

## B');
    testing.assertEqual($local.children[1].kind, "topic");
}

# `{ref}` is a doctree ref: without a title the renderer shows the target's
# text; a target without one (a labelled paragraph) gives the label.
func testRefRoleIsARef() {
    def doc as doctree.Node init parse('(sec)=
# Section

(para)=
Text.

See {ref}`sec`, {ref}`here <sec>`, {ref}`para`, {numref}`sec`.');
    def p as doctree.Node init $doc.children[2];
    testing.assertEqual($p.children[1].kind, "ref");
    testing.assertEqual($p.children[1].url, "#sec");
    testing.assertEqual(len($p.children[1].children), 0);
    testing.assertEqual(doctree.text($p.children[3]), "here");
    testing.assertEqual(doctree.text($p.children[5]), "para");
    testing.assertEqual($p.children[7].kind, "link");
    testing.assertEqual(
        doctree.render("html", $doc),
        "<h1 id=\"sec\">Section</h1><p id=\"para\">Text.</p><p>See <a href=\"#sec\">Section</a>, " +
            "<a href=\"#sec\">here</a>, <a href=\"#para\">para</a>, " +
            "<a href=\"#sec\">Section</a>.</p>");
    testing.assertEqual(json.asInt(doctree.toJson($doc), "/doctree"), 2);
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

# Positions are source lines and columns: front matter, `%` comments and the
# lines a `$$` block adds do not move them; a directive's own node starts at
# its fence, its body where it sits, an eval-rst body too.
func testBlockPositions() {
    def src as string init '---
title: T
---
# Head

% comment
Para

$$x$$

- item

  ```{note}
  Inside *note*

  - nested
  ```

:::{warning}
Warn
:::

```{eval-rst}
Para in rst

* a
```
After
';
    testing.assertEqual(
        positions(parse($src)),
        [
            "heading 4:1",
            "paragraph 7:1",
            "math 9:1",
            "list 11:1",
            "item 11:1",
            "paragraph 11:3",
            "admonition 13:3",
            "paragraph 14:3",
            "list 16:3",
            "item 16:3",
            "admonition 19:1",
            "paragraph 20:1",
            "paragraph 24:1",
            "list 26:1",
            "item 26:1",
            "paragraph 28:1"
        ]);
}

# --- metadata (M31.2) ---

# Front matter fills the root's meta: the known keys, other scalars into
# `extra`; a list or map value stays only in frontMatter's YAML.
func testFrontMatterMeta() {
    def src as string init "---\ntitle: Doc\nauthors:\n  - name: Ada\n    affiliation: X\n" +
        "  - Bob\ndate: 2026-12-09\nlang: en\nkeywords: [a, b]\nversion: 3\n" +
        "exports: [\{format: pdf\}]\n---\n# H\n";
    def doc as doctree.Node init parse($src);
    testing.assertEqual($doc.meta.title, "Doc");
    testing.assertEqual($doc.meta.authors, ["Ada", "Bob"]);
    testing.assertEqual($doc.meta.date, "2026-12-09");
    testing.assertEqual($doc.meta.lang, "en");
    testing.assertEqual($doc.meta.keywords, ["a", "b"]);
    testing.assertEqual($doc.meta.extra, {"version": "3"});
    testing.assertContains(frontMatter($src), "exports:");
    def h as doctree.HtmlOptions;
    $h.standalone = true;
    testing.assertContains(doctree.renderHtml($doc, $h), "<html lang=\"en\">");
    testing.assertEqual(
        doctree.layoutPdf($doc, doctree.pdfDefaults()).doc.info["Author"],
        "Ada, Bob");
    testing.assertTrue(doctree.fromJson(doctree.toJson($doc)) == $doc);
}

func strictParse(src as string) {
    def o as Options;
    $o.strict = true;
    parse($src, $o);
}

# Front matter of the wrong shape is a diagnostic on line 1 (strict: an
# error); the document is read without the metadata.
func testFrontMatterProblems() {
    def src as string init "---\ntitle: [a]\n---\nText\n";
    def ds as list of Diagnostic init check($src);
    testing.assertEqual(len($ds), 1);
    testing.assertEqual($ds[0].line, 1);
    testing.assertContains($ds[0].message, "front matter: title must be a scalar");
    testing.assertEqual(parse($src).meta.title, "");
    testing.assertThrowsArgs("strictParse", [$src], "myst");
}

# --- writing MyST (M31.5) ---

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
use fs;

# Sources whose trees the writer must write back as themselves: the normal
# form corpus above and the directives and roles `parse` reads.
def const TW_SAMPLES as list of string init [
    "---\ntitle: T\n---\n# Title\n\nSome *emphasis* and \{abbr\}`HTML (HyperText)`.\n",
    "```\{note\}\nAn admonition.\n```\n\n```\{code-block\} python\nx = 1\n```\n",
    "(target)=\n## Section\n\nSee \{ref\}`target` and \{math\}`x^2`.\n",
    "- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n",
    "```\{figure\} img.png\n:alt: An image\n:width: 10px\n:figclass: wide\n\nThe caption.\n\n" +
        "A legend.\n```\n\n```\{topic\} T\nBody.\n```\n\n```\{sidebar\} S\nSide.\n```\n",
    "```\{admonition\} My title\n:class: extra\n\nBody *x*.\n```\n\n```\{container\} a b\nIn.\n" +
        "```\n\n```\{rubric\} R\n```\n",
    "H\{sub\}`2`O and x\{sup\}`2` \{kbd\}`Ctrl` \{guilabel\}`OK` and $x+1$\n\n$$\na = b\n$$\n\n" +
        "% comment\n\n+++\n\nText 100% and \\$5.\n",
    "(para)=\nA paragraph [^1].\n\n[^1]: Note.\n\n> [!TIP] Tip title\n> body\n\n```\{epigraph\}\n" +
        "Quote.\n```\n\n```\{seealso\}\nOther.\n```\n",
    "```\{contents\} Contents\n:depth: 2\n```\n\n# A\n\n## B\n\nSee \{ref\}`b-text <para2>`.\n\n" +
        "(para2)=\nx\n",
    "```\{raw\} html\n<b>x</b>\n```\n\n```\{table\} Cap\n| a |\n|---|\n| b |\n```\n",
    "# A\n\n```\{contents\}\n:local:\n```\n\n## B\n\n### C\n",
    "```\{contents\} In here\n:local:\n```\n\n# A\n\n## B\n",
    "```\{figure\} a.png\n:target: http://x.dev\n:alt: z\n\nCap.\n```\n",
    "a[^1] b[^x].\n\n[^1]: one\n[^x]: two\n",
    "(lab)=\n> a[^1] b[^2]\n>\n> [^1]: one\n> [^2]: two\n\n```\{note\}\nc[^1]\n\n[^1]: three\n```\n"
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

func twTextNode(s as string) as doctree.Node {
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

func twRefusal(t as doctree.Node) as string {
    try {
        write($t, twDefault());
    } catch (e) {
        testing.assertEqual($e.kind, "doctree");
        return $e.message;
    }
    return "";
}

# twLeaf is a code, html_block or math node of `text` in language `lang`.
func twLeaf(kind as string, text as string, lang as string) as doctree.Node {
    def n as doctree.Node init twNode($kind, []);
    $n.text = $text;
    $n.lang = $lang;
    return $n;
}

# Code, HTML and TeX lines indented by tabs write and read back as they were,
# also as a math directive and inside a list item.
func testWriteRoundTripsLeadingTabs() {
    def leaves as list of doctree.Node init [
        twLeaf("code", "\tx\n  \ty", ""),
        twLeaf("html_block", "<div>\n\tx</div>", ""),
        twLeaf("math", "\tx \\\\\n\t\ty", "")
    ];
    for (def leaf in $leaves) {
        def item as doctree.Node init twNode("item", [$leaf]);
        def lst as doctree.Node init twNode("list", [$item]);
        for (def t in [twNode("document", [$leaf]), twNode("document", [$lst])]) {
            def n as doctree.Node init doctree.normalize($t);
            testing.assertTrue(twBack($n, twDefault()) == $n);
        }
    }
}

# Every sample reads back as itself, with the options set either way.
func testWriteRoundTripsSamples() {
    def alt as WriteOptions init twDefault();
    $alt.width = 12;
    $alt.bullet = "+";
    $alt.emphasis = "_";
    $alt.strong = "__";
    $alt.headingStyle = "setext";
    for (def src in TW_SAMPLES) {
        def t as doctree.Node init twTree($src);
        testing.assertTrue(twBack($t, twDefault()) == $t);
        testing.assertTrue(twBack($t, $alt) == $t);
    }
}

# A Markdown page reads back as itself through MyST too: `$`, `%` and the
# other MyST markup in its text are escaped (run from the repository root;
# skipped elsewhere).
func testWriteRoundTripsDocs() {
    for (def f in ["docs/modules/myst.md", "docs/modules/doctree.md"]) {
        if (not fs.exists($f)) {
            return;
        }
        def t as doctree.Node init doctree.normalize(markdown.parse(fs.readString($f)));
        testing.assertTrue(twBack($t, twDefault()) == $t);
    }
}

# Text that MyST markup could take reads back as text: dollars, a comment or
# block break at a line's start, a colon fence, a role's braces.
func testWriteEscapesMystText() {
    for (def s in [
        "$x$",
        "% not a comment",
        "+++",
        ":::\{note\}",
        "\{x\} y",
        "(t)= not",
        "a $$b$$"
    ]) {
        def t as doctree.Node init doctree.normalize(twNode(
            "document",
            [twNode("paragraph", [twTextNode("q " + $s)])]));
        testing.assertTrue(twBack($t, twDefault()) == $t);
        def at as doctree.Node init doctree.normalize(twNode(
            "document",
            [twNode("paragraph", [twTextNode($s)])]));
        if (not strings.startsWith($s, "(")) {
            testing.assertTrue(twBack($at, twDefault()) == $at);
        }
    }
    testing.assertEqual(
        write(twNode("document", [twNode("paragraph", [twTextNode("% x $y$")])]), twDefault()),
        "&#37; x \\$y\\$\n");
}

# What MyST cannot express is refused, naming the node.
func testWriteRefusals() {
    def lb as doctree.Node init twNode("line_block", [twNode("line", [twTextNode("x")])]);
    testing.assertEqual(
        twRefusal(twNode("document", [$lb])),
        "myst.write: /root/children/0: myst has no line_block (onLoss \"refuse\")");
    def para as doctree.Node init twNode("paragraph", [twTextNode("x")]);
    def cases as map of string to doctree.Node init {
        "a code span after \{name\} as a role": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        twTextNode("a \{x\}"),
                        doctree.Node{
                            kind: "codespan",
                            text: "y",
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
            ]),
        "as a target": twNode("document", [twNode("paragraph", [twTextNode("(x)= y")])]),
        "a MyST label cannot be this id": twNode(
            "document",
            [
                doctree.Node{
                    kind: "paragraph",
                    attrs: {"id": "1 x"},
                    children: [twTextNode("x")],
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
        "this admonition's kind and title": twNode(
            "document",
            [
                doctree.Node{
                    kind: "admonition",
                    lang: "custom",
                    title: "Other",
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
        "a myst admonition needs content": twNode(
            "document",
            [
                doctree.Node{
                    kind: "admonition",
                    lang: "danger",
                    level: 0,
                    text: "",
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
        "a topic directive needs a one-line title": twNode(
            "document",
            [
                doctree.Node{
                    kind: "topic",
                    title: "a\nb",
                    children: [$para],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    align: "",
                    attrs: {},
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
            ]),
        "a rubric directive holds one line": twNode(
            "document",
            [
                twNode(
                    "rubric",
                    [
                        doctree.Node{
                            kind: "emphasis",
                            children: [twTextNode("x")],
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
                    ])
            ]),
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
        "epigraph, highlights or pull-quote": twNode(
            "document",
            [
                doctree.Node{
                    kind: "quote",
                    attrs: {"class": "fancy"},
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
        "a figure directive opens with its image": twNode(
            "document",
            [twNode("figure", [twNode("caption", [twTextNode("c")])])]),
        "a math directive cannot hold": twNode(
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
        "info opens with \{": twNode(
            "document",
            [
                doctree.Node{
                    kind: "code",
                    lang: "\{x\}",
                    text: "y",
                    attrs: {"info": "\{x\}"},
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
        "myst writes a span of class guilabel": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        doctree.Node{
                            kind: "span",
                            attrs: {"class": "other"},
                            children: [twTextNode("x")],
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
        "an abbreviation holds plain text only": twNode(
            "document",
            [twNode("paragraph", [twNode("abbr", [twNode("emphasis", [twTextNode("x")])])])]),
        "a contents directive needs a one-line title": twNode(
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
        "a directive's class reads back changed": twNode(
            "document",
            [
                doctree.Node{
                    kind: "rubric",
                    attrs: {"class": "A_b"},
                    children: [twTextNode("r")],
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
        "this directive cannot carry the attribute": twNode(
            "document",
            [
                doctree.Node{
                    kind: "topic",
                    title: "T",
                    attrs: {"class": "plain"},
                    children: [$para],
                    level: 0,
                    text: "",
                    lang: "",
                    ordered: false,
                    url: "",
                    align: "",
                    line: 0,
                    col: 0,
                    meta: TW_META
                }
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
        "a figure's alt text is one trimmed line": twNode(
            "document",
            [
                twNode(
                    "figure",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "u",
                            text: " a",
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
        "a figure's image carries width and height only": twNode(
            "document",
            [
                twNode(
                    "figure",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "u",
                            text: "u",
                            attrs: {"k": "v"},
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
        "a figure's image needs a URL without spaces": twNode(
            "document",
            [
                twNode(
                    "figure",
                    [
                        doctree.Node{
                            kind: "image",
                            url: "u",
                            text: "u",
                            title: "t",
                            level: 0,
                            lang: "",
                            ordered: false,
                            align: "",
                            attrs: {},
                            children: [],
                            line: 0,
                            col: 0,
                            meta: TW_META
                        }
                    ])
            ]),
        "a figure's legend follows its caption": twNode(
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
                        twNode("legend", [$para])
                    ])
            ]),
        "a role cannot hold this text": twNode(
            "document",
            [twNode("paragraph", [twNode("subscript", [twTextNode("a\nb")])])]),
        "a role holds plain text only": twNode(
            "document",
            [twNode("paragraph", [twNode("subscript", [twNode("emphasis", [twTextNode("a")])])])]),
        "a reference shows plain text only": twNode(
            "document",
            [
                twNode(
                    "paragraph",
                    [
                        doctree.Node{
                            kind: "ref",
                            url: "#x",
                            children: [twTextNode(" x")],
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
                    ])
            ])
    };
    for (def want in $cases) {
        def got as string init twRefusal(doctree.normalize($cases[$want]));
        if (not strings.contains($got, $want)) {
            testing.assertEqual($got, $want);
        }
    }
}

# Under "drop" what MyST lacks is left out; extensions (M31.9) are refused,
# dropped, or written by the caller's hook.
func twHook(n as doctree.Node) as string {
    return "<aside>" + doctree.text($n) + "</aside>";
}

func testWriteDropAndExtensions() {
    def box as doctree.Node init doctree.Node{
        kind: "container",
        attrs: {"class": "x-acme-callout"},
        children: [twNode("paragraph", [twTextNode("Hi")])],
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
            twNode("line_block", [twNode("line", [twTextNode("l")])]),
            twNode("paragraph", [twTextNode("a")])
        ]);
    testing.assertEqual(
        twRefusal($t),
        "myst.write: /root/children/0: myst has no extension container " +
            "(onLoss \"refuse\"; 1 more)");
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    testing.assertEqual(write($t, $o), "a\n");
    def h as WriteOptions init twDefault();
    $h.extension = twHook;
    $h.onLoss = "drop";
    testing.assertEqual(write($t, $h), "<aside>Hi</aside>\n\na\n");
}

# The delimiters of styled runs are chosen with their neighbours and the
# runs around them in view (markdown's writer, shared): each tree reads back
# as itself under "refuse" and "drop" alike.
func testWriteDelimitersInContext() {
    def o as WriteOptions init twDefault();
    $o.onLoss = "drop";
    for (def src in ["_a_**b**c\n", "**&*^__`x__&&**\n"]) {
        def t as doctree.Node init twTree($src);
        testing.assertTrue(twBack($t, twDefault()) == $t);
        testing.assertTrue(twBack($t, $o) == $t);
    }
}

# The table lists what the writer writes: each kind it lists occurs in a
# sample that reads back as itself.
func testWriteCapsMatchWriter() {
    def seen as map of string to bool init {};
    for (def src in TW_SAMPLES) {
        $seen = twKinds(twTree($src), $seen);
    }
    $seen = twKinds(
        twTree("Term\n: Def\n\n<div>x</div>\n\n<!-- pagebreak -->\n\n***\n\n" +
            "**st** [l](u) ~~s~~ ==h== `c` ![i](p.png) <b>x</b> a  \nb\n"),
        $seen);
    def missing as list of string init [];
    for (def kind in WRITE_CAPS.kinds) {
        if (not maps.has($seen, $kind)) {
            $missing[] = $kind;
        }
    }
    testing.assertEqual($missing, []);
}

func twKinds(n as doctree.Node, into as map of string to bool) as map of string to bool {
    $into[$n.kind] = true;
    for (def c in $n.children) {
        $into = twKinds($c, $into);
    }
    return $into;
}

# Options made without fields is the omitted argument.
func testOptionsOptional() {
    def src as string init "# T\n\n<b>raw</b> and $x$\n";
    def none as Options;
    testing.assertEqual(parse($src, $none), parse($src));
    testing.assertEqual(toHtml($src, $none), toHtml($src));
    def o as Options;
    $o.allowRawHtml = true;
    $o.noDollarMath = true;
    testing.assertContains(toHtml($src, $o), "<b>raw</b>");
    testing.assertFalse(strings.contains(toHtml($src), "<b>raw</b>"));
}

func twWriteWith(o as WriteOptions) {
    write(twNode("paragraph", [twTextNode("x")]), $o);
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
        "doctree: myst.write: onLoss must be \"drop\" or \"refuse\", got \"\"");
}

func twWriteLossy(o as WriteOptions) {
    write(twNode("line_block", [twNode("line", [twTextNode("x")])]), $o);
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
        [twNode("line_block", [twNode("line", [twTextNode("x")])])],
        "doctree");
}

use time;

# Repeated titles get their contents ids in linear time: the next suffix is
# kept per slug. Up to three attempts, as timing is noisy.
func testRepeatedTitlesContentsLinearTime() {
    def tries as list of string init [];
    while (len($tries) < 3) {
        def small as int init twContentsMillis(500);
        def big as int init twContentsMillis(4000);
        if ($big < 16 * $small + 500) {
            break;
        }
        $tries[] = "500 in {$small} ms, 4000 in {$big} ms";
    }
    testing.assertEqual("{$tries} within bound: {len($tries) < 3}", "{$tries} within bound: true");
    def ids as list of string init [];
    for (def c in parse('```{contents}' + "\n```\n\n# A\n\n# A\n\n# A 2\n\n# A\n").children) {
        if ($c.kind == "heading") {
            $ids[] = $c.attrs["id"];
        }
    }
    testing.assertEqual($ids, ["a", "a-2", "a-2-2", "a-3"]);
}

func twContentsMillis(n as int) as int {
    def src as string init '```{contents}' + "\n```\n\n" +
        strings.replicate("# Title\n\nx\n\n", $n);
    def t0 as time.Time init time.now();
    parse($src);
    return time.milliseconds(time.sub(time.now(), $t0));
}

# --- one budget for the document, lines and strict options ------------

func parseKind(src as string) as string {
    try {
        parse($src);
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

# lineDiags are the problems of `src` as "line: message" with the message cut.
func lineDiags(src as string) as list of string {
    def out as list of string init [];
    for (def d in check($src)) {
        $out[] = "{$d.line}: " + $d.message[..math.min(len($d.message), 24)];
    }
    return $out;
}

func budgetLeft(n as int) as Ctx {
    def ctx as Ctx;
    $ctx.lines = [];
    $ctx.state = kv.open();
    kv.set($ctx.state, "nodes", "{MAX_NODES - $n}", 0);
    kv.set($ctx.state, "block", "", 0);
    return $ctx;
}

func blocksWithin(src as string, n as int) as string {
    def ctx as Ctx init budgetLeft($n);
    defer kv.close($ctx.state);
    try {
        blocks($src, 1, $ctx, 0);
    } catch (e) {
        return $e.kind;
    }
    return "ok";
}

# The nodes of every directive's content count together.
func testDirectivesShareOneBudget() {
    def note as string init "```" + '{note}' + "\na\n\nb\n```\n\n";
    testing.assertEqual(blocksWithin(strings.replicate($note, 10), 60), "ok");
    testing.assertEqual(blocksWithin(strings.replicate($note, 10), 40), "limit");
    # A csv-table's cells count before they are built, the padded ones too.
    def wide as string init "```" + '{csv-table}' + "\n,,,,,,,,,b\na\na\n```\n\n";
    testing.assertEqual(blocksWithin($wide, 60), "ok");
    testing.assertEqual(blocksWithin($wide, 30), "limit");
    testing.assertEqual(blocksWithin("```" + '{eval-rst}' + "\n*a* *b* *c*\n```\n", 6), "limit");
    testing.assertEqual(blocksWithin("a", 0), "limit");
}

# Many local contents lists over many sections: each entry counts.
func testContentsEntriesCount() {
    def toc as string init "```" + '{contents}' + "\n:local:\n```\n\n";
    def src as string init "# A\n\n" + strings.replicate($toc, 1200) +
        strings.replicate("## x\n\n", 1200);
    testing.assertEqual(parseKind($src), "limit");
}

# A title copied into many references counts by its length.
func testCopiedTitlesCount() {
    def src as string init "(a)=\n# " + strings.replicate("x", 128000) + "\n\n" +
        strings.replicate('{numref}`a` ', 120);
    testing.assertEqual(parseKind($src), "limit");
}

# Openers of `$$` without a closer, and roles without a target, are linear.
func testUnclosedMathAndLostRoles() {
    def src as string init strings.replicate("$$x\n\n", 3000);
    testing.assertEqual(len(parse($src).children), 3000);
    def many as list of string init [];
    for (def k in 0..1500) {
        $many[] = '{ref}`z' + "{$k}" + '`';
    }
    def ds as list of Diagnostic init check(strings.join($many, "\n\n"));
    testing.assertEqual(len($ds), 1500);
    testing.assertEqual($ds[1499].line, 2999);
}

func testLinesOfRolesAndTargets() {
    testing.assertEqual(
        lineDiags('The foo tool.

{foo}`x` and
{foo}`y`, {ref}`foo`

- a
- {ref}`b`

| {foo}`c` |
|---|
| {foo}`d` |

(end)=
'),
        [
            "3: Unknown role \"foo\"; kept",
            "4: Unknown role \"foo\"; kept",
            "4: Unknown target \"foo\" in ",
            "7: Unknown target \"b\" in a ",
            "9: Unknown role \"foo\"; kept",
            "11: Unknown role \"foo\"; kept",
            "13: Target \"(end)=\" has noth"
        ]);
}

# A directive in a quote has its lines, and its content is no document: a rule
# that opens it is no front matter.
func testDirectiveInAQuote() {
    def src as string init "one\n\n> ```" + '{note}' + "\n> body " + '{zork}' + "`x`\n> ```\n";
    testing.assertEqual(lineDiags($src), ["4: Unknown role \"zork\"; kep"]);
    def ps as list of doctree.Node init doctree.findAll(parse($src), "quote/admonition/paragraph");
    testing.assertEqual($ps[0].line, 4);
    def ruled as string init h("> ```" + '{note}' +
        "\n> :class: c\n> ---\n> kept\n> ---\n> b\n> ```");
    testing.assertContains($ruled, "kept");
    testing.assertEqual(
        lineDiags("```" + '{note}' + " a " + '{foo}' + "`x`\nb " + '{foo}' + "`y`\n```"),
        ["1: Unknown role \"foo\"; kept", "2: Unknown role \"foo\"; kept"]);
}

func testOptionsAreChecked() {
    def toc as string init "# A\n\n```" + '{contents}' + "\n:depth: ";
    testing.assertEqual(
        lineDiags($toc + "99999999999999999999\n```"),
        ["3: The \"contents\" directive"]);
    testing.assertEqual(lineDiags($toc + "x\n```"), ["3: The \"contents\" directive"]);
    testing.assertEqual(lineDiags($toc + "999999999\n```"), []);
    def csv as string init "```" + '{csv-table}' + "\n:header: x,y\n:header-rows: ";
    testing.assertEqual(
        lineDiags($csv + "9223372036854775807\na,b\n```"),
        ["1: The \"csv-table\" directiv"]);
    testing.assertEqual(lineDiags($csv + "2\na,b\n```"), ["1: The \"csv-table\" directiv"]);
    testing.assertEqual(lineDiags($csv + "1\na,b\n```"), []);
    testing.assertEqual(
        lineDiags("```" + '{note}' + "\n---\n# c\nclass: x\nhidden\n---\nb\n```"),
        ["1: Option line \"hidden\" of "]);
    testing.assertEqual(
        lineDiags("```" + '{image}' + " a.png\n:scale: 50%\n```"),
        ["1: The \"image\" directive's "]);
}

# Nothing an attribute list or an info string can hold is taken for a mark.
func testDocumentTextIsNoMark() {
    testing.assertEqual(h('# H {myst-label=x}'), "<h1>H</h1>");
    testing.assertEqual(h('[a](b){myst-label=x}'), '<p><a href="b">a</a></p>');
    testing.assertContains(
        h("```" + '{note}' + " \uE00199999999999999999999\uE001\nx\n```"),
        "admonition");
}

# Every section of a local contents list is in it, whatever the first's level.
func testLocalContentsWithADeeperFirstSection() {
    def out as string init h("# A\n\n```" + '{contents}' +
        "\n:local:\n```\n\n### deep\n\n## b\n\n### c\n\n# D\n\n## e\n");
    testing.assertContains(
        $out,
        '<ul><li><a href="#deep">deep</a></li><li><a href="#b">b</a><ul><li><a href="#c">c</a></li>' +
            '</ul></li></ul></aside>');
}

func testByteOrderMarkAndLineEnds() {
    testing.assertEqual(h("\uFEFF---\ntitle: x\n---\n# a"), "<h1>a</h1>");
    testing.assertEqual(frontMatter("\uFEFF---\ntitle: x\n---\n# a"), "title: x");
    testing.assertEqual(h("a\r\r% c\r\rb"), "<p>a</p><p>b</p>");
}

# Two elements never share an id: a repeated label, or one that gives the id of
# another, is reported and gets a numbered id.
func testRepeatedLabelsGetTheirOwnId() {
    def src as string init "(a)=\n# One\n\n(a)=\n# Two\n\n(A b)=\n# Three\n\n(a-b)=\n# Four\n\n" +
        '{ref}`a` {ref}`a-b`' + "\n";
    testing.assertEqual(
        toHtml($src),
        "<h1 id=\"a\">One</h1><h1 id=\"a-2\">Two</h1><h1 id=\"a-b\">Three</h1>" +
            "<h1 id=\"a-b-2\">Four</h1><p><a href=\"#a\">One</a> <a href=\"#a-b-2\">Four</a></p>");
    testing.assertEqual(
        lineDiags($src),
        ["5: Duplicate target name: \"", "11: Target \"a-b\" has the id "]);
    for (def d in check($src)) {
        testing.assertEqual($d.severity, "warning");
    }
    def note as string init "```" + '{note}' + "\n:name: x\nhi\n```\n\n";
    def out as string init toHtml($note + $note + $note);
    testing.assertTrue(strings.contains($out, "id=\"x\""));
    testing.assertTrue(strings.contains($out, "id=\"x-2\""));
    testing.assertTrue(strings.contains($out, "id=\"x-3\""));
    testing.assertEqual(len(check("(a)=\n# One\n\n(b)=\n# Two\n")), 0);
}

# A directive's content numbers its footnotes from 1, with ids of its own.
func testDirectiveFootnotesHaveTheirOwnIds() {
    def note as string init "```" + '{note}' + "\nb[^1]\n\n[^1]: N\n```\n\n";
    def doc as doctree.Node init parse("a[^1]\n\n" + $note + $note + "[^1]: M\n");
    testing.assertEqual($doc.children[0].children[1].url, "#fn-1");
    testing.assertEqual($doc.children[1].children[0].children[1].url, "#fn-d1-1");
    testing.assertEqual($doc.children[1].children[1].attrs["id"], "fn-d1-1");
    testing.assertEqual($doc.children[1].children[1].attrs["backref"], "fnref-d1-1");
    testing.assertEqual($doc.children[2].children[1].attrs["id"], "fn-d2-1");
    testing.assertEqual(
        write($doc, twDefault()),
        "a[^1]\n\n" + strings.trimRight($note) + "\n\n" + $note + "[^1]: M\n");
}

# The text parsed again as directive content is counted over all levels.
func testNestedContentIsCounted() {
    def ctx as Ctx init budgetLeft(1000);
    defer kv.close($ctx.state);
    kv.set($ctx.state, "content", "{MAX_CONTENT - 60}", 0);
    def kind as string init "ok";
    try {
        blocks(strings.replicate(":::" + '{note}' + "\n", 5) + "x\n", 1, $ctx, 0);
    } catch (e) {
        $kind = $e.kind;
    }
    testing.assertEqual($kind, "limit");
}

func testWriteFootnotesWithoutTargets() {
    testing.assertEqual(
        write(parse("a[^1] b[^2].\n\n[^1]: one\n[^2]: two\n"), twDefault()),
        "a[^1] b[^2].\n\n[^1]: one\n\n[^2]: two\n");
    testing.assertEqual(
        write(parse("(l)=\n> a[^1]\n>\n> [^1]: one\n"), twDefault()),
        "(l)=\n\n> a[^1]\n\n[^1]: one\n");
}

# What a `{code-block}` would change is a plain fence, and HTML that is no block
# of its own a `{raw}` directive.
func testWriteFencesThatReadBack() {
    testing.assertEqual(write(twLeaf("code", ":x: y", "py"), twDefault()), "```py\n:x: y\n```\n");
    testing.assertEqual(write(twLeaf("code", "x", "Py"), twDefault()), "```Py\nx\n```\n");
    testing.assertEqual(
        write(twLeaf("html_block", "<b>x</b>", ""), twDefault()),
        "```" + '{raw} html' + "\n<b>x</b>\n```\n");
    testing.assertEqual(
        write(twLeaf("html_block", "<div>x</div>", ""), twDefault()),
        "<div>x</div>\n");
}

func testNestingIsCountedBeforeParsing() {
    # 60 levels closed properly, each outer fence longer than the inner ones.
    def deep as list of string init [];
    for (def k in 0..60) {
        $deep[] = strings.replicate(":", 70 - $k) + '{note}';
    }
    $deep[] = "text";
    for (def k in 0..60) {
        $deep[] = strings.replicate(":", 11 + $k);
    }
    def kinds as list of string init [];
    for (def src in [strings.replicate(':::{note}' + "\n", 20000), strings.join($deep, "\n")]) {
        try {
            toHtml($src);
            $kinds[] = "none";
        } catch (e) {
            $kinds[] = $e.kind;
        }
    }
    testing.assertEqual($kinds, ["limit", "limit"]);
}

func testNestingCountsOnlyOpenFences() {
    # 100 siblings, the fences in a code block and a fence that closes several.
    testing.assertContains(toHtml(strings.replicate(':::{note}' + "\nx\n:::\n", 100)), "x");
    def code as string init "```text\n" + strings.replicate(':::{note}' + "\n", 100) + "```\n";
    testing.assertContains(toHtml($code), ':::{note}');
    testing.assertContains(
        toHtml(strings.replicate('::::{note}' + "\n" + ':::{tip}' + "\nx\n::::\n", 60)),
        "x");
}
