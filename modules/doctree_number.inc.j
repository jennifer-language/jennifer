# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
#
# doctree_number.inc.j - numbering (`number`, M31.25) and the helpers the
# renderers print numbers with. Included (textual splice) into doctree.j; it
# declares no `use` of its own and relies on the includer's imports and helpers
# (Node, nodeOf, textNode, treeFail, checkRender, isDocumentTitle, KIND_CLASS,
# MAX_JSON_NODES). Private to the doctree module but for `number` and
# `NumberOptions`.
#
# How every renderer prints a node's `attrs["number"]` (N below; "" or absent:
# nothing is printed, the node renders as if unnumbered):
#
#   node            label         plain text (ANSI, renderText, PDF)
#   heading         N             "N Title": the label, one space, the title
#   figure          Figure N      "Figure N: Caption"; no caption: "Figure N"
#   table (title)   Table N       "Table N: Title"; no title: "Table N"
#   toc entry       N             "N Title", as the heading
#   ref, no text    Section N     a heading target; "Figure N" / "Table N"
#
# HTML puts the label of a heading, a caption or a contents entry in
# `<span class="number">`, followed by one space and the text:
#   <h2 id="x"><span class="number">1.2</span> Title</h2>
#   <figcaption><p><span class="number">Figure 3:</span> Caption</p></figcaption>
#   <caption><span class="number">Table 2:</span> Title</caption>
#   <li><a href="#x"><span class="number">1.2</span> Title</a></li>
# A numbered figure without a caption gets a caption of its label alone
# (`<figcaption><p><span class="number">Figure 3</span></p></figcaption>`), a
# numbered table without a title a title of its label alone (no colon). A
# `ref` without children to a numbered target shows "Section 2.1", "Figure 3"
# or "Table 2" as plain text in its link. The words are English; a renderer
# with a translation table (PdfOptions' labels) may translate "Figure",
# "Table" and "Section", keeping the separators.

/**
 * Options for `number`. The zero value numbers headings of every level from
 * the shallowest down, and figures and tables 1, 2, ... through the
 * document.
 * @field firstLevel {int} the heading level whose numbers have one part (0,
 *   the default: the shallowest level of the tree's headings but a document
 *   title, so an rst document's sections start at 1). Headings above it are
 *   not numbered and do not restart the numbers under them
 * @field lastLevel {int} the deepest heading level numbered, 1-6 (default
 *   6); deeper headings are counted but not numbered
 * @field perChapter {bool} figures and tables restart at each heading of
 *   `firstLevel` and are numbered `chapter.n` (`2.3`: the third of chapter
 *   2; `0.n` before the first chapter); false numbers them 1, 2, ... through
 *   the document
 */
export def struct NumberOptions {
    firstLevel as int,
    lastLevel as int init 6,
    perChapter as bool
};

# The counters numbering is at: one per heading level (index 0 is level 1),
# the figures and tables so far, and the current chapter's number.
def struct NumState {
    heads as list of int,
    figures as int,
    tables as int,
    chapter as int
};

# A numbered node and the counters after it.
def struct NumStep {
    node as Node,
    state as NumState
};

func numberFail(msg as string) {
    treeFail("doctree.number: " + $msg);
}

# shallowestHeading is the lowest level of a heading under `n` but a
# document title (7 for none).
func shallowestHeading(n as Node) as int {
    if ($n.kind == "heading") {
        if (isDocumentTitle($n)) {
            return 7;
        }
        return $n.level;
    }
    def low as int init 7;
    for (def c in $n.children) {
        def l as int init shallowestHeading($c);
        if ($l < $low) {
            $low = $l;
        }
    }
    return $low;
}

# numberOptions checks the options and fills in the defaults for `tree`.
func numberOptions(opts as NumberOptions, tree as Node) as NumberOptions {
    if ($opts.firstLevel < 0 or $opts.firstLevel > 6) {
        numberFail("firstLevel must be 0-6, got {$opts.firstLevel}");
    }
    if ($opts.lastLevel < 1 or $opts.lastLevel > 6) {
        numberFail("lastLevel must be 1-6, got {$opts.lastLevel}");
    }
    def o as NumberOptions init $opts;
    if ($o.firstLevel == 0) {
        $o.firstLevel = shallowestHeading($tree);
        if ($o.firstLevel == 7) {
            $o.firstLevel = 1;
        }
    }
    if ($opts.firstLevel > 0 and $o.lastLevel < $o.firstLevel) {
        numberFail("lastLevel {$o.lastLevel} is above firstLevel {$o.firstLevel}");
    }
    return $o;
}

# numbered reports whether `n` is a kind `number` numbers: a heading, a
# figure or a table.
func numbered(n as Node) as bool {
    return $n.kind == "heading" or $n.kind == "figure" or $n.kind == "table";
}

# hasCaption reports whether a figure holds a caption.
func hasCaption(n as Node) as bool {
    for (def c in $n.children) {
        if ($c.kind == "caption") {
            return true;
        }
    }
    return false;
}

# headingNumber advances the counters to a heading of `level` and returns the
# heading's number ("" for a level outside firstLevel..lastLevel).
func headingNumber(st as NumState, level as int, o as NumberOptions) as NumStep {
    def out as NumStep init NumStep{node: nodeOf("heading"), state: $st};
    if ($level < $o.firstLevel) {
        return $out;
    }
    $out.state.heads[$level - 1] = $out.state.heads[$level - 1] + 1;
    for (def k in $level..6) {
        $out.state.heads[$k] = 0;
    }
    if ($level == $o.firstLevel) {
        $out.state.chapter = $out.state.heads[$level - 1];
        if ($o.perChapter) {
            $out.state.figures = 0;
            $out.state.tables = 0;
        }
    }
    if ($level <= $o.lastLevel) {
        def parts as list of string init [];
        for (def k in ($o.firstLevel - 1)..$level) {
            $parts[] = "{$out.state.heads[$k]}";
        }
        $out.node.attrs = {"number": strings.join($parts, ".")};
    }
    return $out;
}

# floatNumber is the number of the `count`th figure or table.
func floatNumber(st as NumState, count as int, o as NumberOptions) as string {
    if ($o.perChapter) {
        return "{$st.chapter}.{$count}";
    }
    return "{$count}";
}

# numberAt numbers `n` and its subtree: the node's own number first, then its
# children's in document order. Every `number` it does not set on a heading,
# figure or table is removed, so numbering a numbered tree gives the same tree.
func numberAt(n as Node, st as NumState, o as NumberOptions) as NumStep {
    if (maps.has(KIND_CLASS, $n.kind) and KIND_CLASS[$n.kind] == "inline") {
        return NumStep{node: $n, state: $st};
    }
    def out as Node init shell($n);
    if (numbered($n) and maps.has($n.attrs, "number")) {
        $out.attrs = maps.without($n.attrs, ["number"]);
    }
    def num as string init "";
    if ($n.kind == "heading" and not isDocumentTitle($n)) {
        def step as NumStep init headingNumber($st, $n.level, $o);
        $st = $step.state;
        $num = attr($step.node, "number");
    } elseif ($n.kind == "figure" and hasCaption($n)) {
        $st.figures = $st.figures + 1;
        $num = floatNumber($st, $st.figures, $o);
    } elseif ($n.kind == "table" and $n.title != "") {
        $st.tables = $st.tables + 1;
        $num = floatNumber($st, $st.tables, $o);
    }
    if ($num != "") {
        $out.attrs["number"] = $num;
    }
    for (def c in $n.children) {
        def step as NumStep init numberAt($c, $st, $o);
        $out.children[] = $step.node;
        $st = $step.state;
    }
    return NumStep{node: $out, state: $st};
}

/**
 * Number a tree's headings, figures and tables: a transform that sets
 * `attrs["number"]`, which the renderers print (a heading as "1.2 Title", a
 * caption as "Figure 3: ...", a table title as "Table 2: ...", a contents
 * entry as its heading) and a `ref` without text shows ("Section 1.2",
 * "Figure 3", "Table 2"). Headings get dotted numbers from `firstLevel` down
 * to `lastLevel` (`1.2.3`; a level skipped counts as 0: `1.0.1`), a document
 * title (a heading of class `title`, as rst marks it) none. Figures with a
 * caption and tables with a title are numbered in document order, through
 * the document or per chapter. A `number` the options do not give is removed
 * from every heading, figure and table, so numbering a numbered tree gives
 * the same tree.
 * @param tree {Node} the document (or a subtree)
 * @param opts? {NumberOptions} which levels, and figures per chapter or not
 *   (`NumberOptions{}` when left out)
 * @return {Node} the tree with its numbers
 * @throws {Error} kind "doctree": a bad option; a tree the renderers refuse
 *   (a heading level outside 1-6, ...)
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * def o as doctree.NumberOptions;
 * $o.perChapter = true;
 * def doc as doctree.Node init doctree.number(markdown.parse($src), $o);
 * io.printf("%s", doctree.render("html", $doc));
 */
export func number(tree as Node, opts? as NumberOptions) as Node {
    checkRender($tree, 1, MAX_JSON_NODES);
    def o as NumberOptions init numberOptions($opts, $tree);
    def st as NumState init NumState{heads: [0, 0, 0, 0, 0, 0], figures: 0, tables: 0, chapter: 0};
    return numberAt($tree, $st, $o).node;
}

# --- printing numbers ----------------------------------------------

# numberOf is a heading's, figure's or table's number ("" for none).
func numberOf(n as Node) as string {
    if (not numbered($n) or not maps.has($n.attrs, "number")) {
        return "";
    }
    return $n.attrs["number"];
}

# numberLabel is what a numbered node is called: a heading its number, a
# figure "Figure N", a table "Table N" ("" for no number).
func numberLabel(n as Node) as string {
    def num as string init numberOf($n);
    if ($num == "") {
        return "";
    }
    match ($n.kind) {
        when "figure" { return "Figure " + $num; }
        when "table" { return "Table " + $num; }
    }
    return $num;
}

# captionLabel is the label a figure's caption or a table's title starts
# with: "Figure N:" before text, "Figure N" alone.
func captionLabel(n as Node, withText as bool) as string {
    def label as string init numberLabel($n);
    if ($label != "" and $withText) {
        return $label + ":";
    }
    return $label;
}

# refLabel is what a `ref` without text shows for a numbered target:
# "Section N", "Figure N", "Table N" ("" for a target without a number).
func refLabel(n as Node) as string {
    if ($n.kind == "heading" and numberOf($n) != "") {
        return "Section " + numberOf($n);
    }
    return numberLabel($n);
}

# numberSpan is the inline nodes a label goes in before text: a span of class
# `number` holding it, and a space when text follows.
func numberSpan(label as string, withText as bool) as list of Node {
    def span as Node init nodeOf("span");
    $span.attrs = {"class": "number"};
    $span.children = [textNode($label)];
    if (not $withText) {
        return [$span];
    }
    return [$span, textNode(" ")];
}

# numberedInline is inline content `ns` with `label` in front of it (as
# numberSpan), or `ns` as it is for no label.
func numberedInline(label as string, ns as list of Node) as list of Node {
    if ($label == "") {
        return $ns;
    }
    def out as list of Node init numberSpan($label, len($ns) > 0);
    for (def c in $ns) {
        $out[] = $c;
    }
    return $out;
}

# numberedText is plain text `s` with `label` in front of it, one space
# between ("" label: `s`; "" text: the label).
func numberedText(label as string, s as string) as string {
    if ($label == "") {
        return $s;
    }
    if ($s == "") {
        return $label;
    }
    return $label + " " + $s;
}
