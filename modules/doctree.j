# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# The PDF layout engine and the HTML / ANSI renderers legitimately run past the
# L201 statement-count limit in a few places. Every other lint check stays active.
# lint-disable-file: L201

/**
 * A format-neutral document tree and its renderers. A `Node` is one element of
 * a document - a heading, a paragraph, a list, a table, a link, a run of text -
 * with its children; a tree of them renders to HTML, XHTML, styled terminal
 * text (ANSI) or a paginated PDF. Readers build trees (`markdown.parse`,
 * `rst.parse`, `myst.parse`), programs build them by hand, and the accessors (`typeOf` /
 * `children` / `text` / `level` / `attr` / `get` / `findAll` / `has`) walk and
 * inspect them - the same vocabulary as `xml` / `html`.
 *
 * Rendering is safe by default: text is escaped, link and image URLs go through
 * an allow-list (`javascript:` becomes `#`), attribute names outside a small
 * allow-list are dropped, and raw HTML blocks are escaped unless `renderHtml` is
 * asked to pass them through.
 * @module doctree
 * @example
 * use io;
 * import "doctree.j" as doctree;
 * def doc as doctree.Node init doctree.Node{kind: "document", children: [
 *     doctree.Node{kind: "heading", level: 1, children: [doctree.Node{kind: "text", text: "Hi"}]}
 * ]};
 * io.printf("%s\n", doctree.render("html", $doc));
 */
import "./html.j" as html;
import "./ansi.j" as ansi;
import "./pdf.j" as pdf;
import "./font.j" as font;
use strings;
use regex;
use convert;
use lists;
use maps;
use math;
use encoding;
use json;
use meta;

include "./doctree_caps.inc.j";
include "./doctree_html.inc.j";
include "./doctree_text.inc.j";
include "./doctree_number.inc.j";
include "./doctree_links.inc.j";
include "./doctree_pdf_links.inc.j";
include "./doctree_pdf_tags.inc.j";

/**
 * One element of a document tree. Its `kind` is a block - `"document"`,
 * `"heading"`, `"paragraph"`, `"code"`, `"list"` (of `"item"`s),
 * `"definition_list"` (of `"def_term"` / `"def_desc"`), `"table"` (of `"row"`s of
 * `"cell"`s), `"quote"`, `"admonition"`, `"thematic_break"`, `"html_block"`,
 * `"page_break"`, `"line_block"` (of `"line"`s), `"footnote"` / `"citation"`,
 * `"figure"` (an image, `"caption"`, `"legend"`), `"topic"`, `"rubric"`,
 * `"container"`, `"math"` (TeX source), `"toc"` (a contents list) - or an
 * inline - `"text"`, `"codespan"`, `"strong"`, `"emphasis"`,
 * `"strikethrough"`, `"highlight"`, `"subscript"`, `"superscript"`, `"link"`,
 * `"image"`, `"line_break"`, `"html_inline"`, `"footnote_ref"` / `"citation_ref"`,
 * `"span"`, `"cite"`, `"abbr"`, `"math_inline"`, `"underline"`, `"ref"` (a
 * cross-reference to an `id`). An `item`, `def_desc`, `cell`, footnote or
 * admonition may hold blocks as well as inline nodes.
 * @field kind {string} the node kind
 * @field level {int} a heading's level (1-6); 0 otherwise
 * @field text {string} literal text (a `text` / `codespan` / `code` node, the
 *   TeX of a `math` / `math_inline`, an `image`'s alt, a `footnote_ref` /
 *   `citation_ref`'s label); "" for a container
 *   (read its content with the `text` accessor)
 * @field lang {string} a fenced `code` block's language ("" if none)
 * @field ordered {bool} whether a `list` is ordered
 * @field url {string} a `link` / `image` target, or a note reference's or a
 *   `ref`'s `#id`
 * @field title {string} a `link` / `image` title, a `topic`'s or `toc`'s
 *   title, or an `abbr`'s expansion ("" if none)
 * @field align {string} a table `cell`'s alignment ("left" / "right" / "center" / "")
 * @field attrs {map of string to string} extra named attributes: a heading /
 *   link / image / code's `{#id .class key="value"}` attribute list (`id` /
 *   `class` / any key, on any node in a hand-built tree), a fenced block's `info`
 *   string, a task `item`'s `task` / `checked` (`true` / `false`), an ordered
 *   `list`'s `start` (digits) and `enumtype` (`1` / `a` / `A` / `i` / `I`), a
 *   `table`'s `headerRows` (digits), a `cell`'s `colspan` / `rowspan` (1-1000),
 *   an `align` (`left` / `right` / `center` / `justify`), a footnote's `label`
 *   and `backref`, a `toc`'s `depth` (1-6). Read with `attr(node, name)`.
 * @field children {list of Node} the child nodes
 * @field line {int} the 1-based source line the node starts on (0: unknown).
 *   The readers set it on block nodes; it is not content: `normalize` clears it
 * @field col {int} the 1-based column the node starts at on that line (0:
 *   unknown)
 * @field meta {Meta} the document's metadata (title, authors, ...); only a
 *   `document` root may set it
 */
export def struct Node {
    kind as string,
    level as int,
    text as string,
    lang as string,
    ordered as bool,
    url as string,
    title as string,
    align as string,
    attrs as map of string to string,
    children as list of Node,
    line as int,
    col as int,
    meta as Meta
};

/**
 * A document's metadata, held by its `document` root (`Node.meta`). The
 * readers fill it from front matter (`myst`, `markdown` with
 * `ParseOptions.frontMatter`) or the title and docinfo (`rst`); `renderHtml`
 * with `standalone` writes it into the page's `<head>`, `layoutPdf` into the
 * PDF Info dictionary. Every field may be left at its zero value.
 * @field title {string} the document's title
 * @field subtitle {string} its subtitle
 * @field authors {list of string} its authors, in order
 * @field date {string} its date, as written
 * @field lang {string} its language (a BCP 47 tag such as `en` or `de-AT`)
 * @field keywords {list of string} its keywords
 * @field extra {map of string to string} any other metadata, as text
 */
export def struct Meta {
    title as string,
    subtitle as string,
    authors as list of string,
    date as string,
    lang as string,
    keywords as list of string,
    extra as map of string to string
};

# metaSet reports whether `m` holds anything: a field not at its zero value.
func metaSet(m as Meta) as bool {
    return $m.title != "" or $m.subtitle != "" or len($m.authors) > 0 or $m.date != "" or
        $m.lang != "" or len($m.keywords) > 0 or len($m.extra) > 0;
}

# treeFail throws a catchable doctree error.
func treeFail(msg as string) {
    throw Error{kind: "doctree", message: $msg};
}

# The narrowest text column the PDF renderer lays out. Each quote, list or
# description level indents the column; nesting that would leave less than this
# is a kind "limit" error instead of text drawn off the page's right edge.
def const MIN_PDF_COLUMN as int init 72;

# The narrowest text width of a PDF table cell (inside its padding). A table
# whose columns cannot all get it is a kind "limit" error, as text that narrow
# cannot be set (pdf.wrapText rejects a width <= 0).
def const MIN_PDF_CELL as int init 12;

# checkColumn throws when an indented column has become too narrow to set text.
func checkColumn(width as int) {
    if ($width < MIN_PDF_COLUMN) {
        throw Error{
            kind: "limit",
            message: "renderPdf: nesting too deep for the page " +
                "(text column under {MIN_PDF_COLUMN}pt)"
        };
    }
}

# nodeOf returns a zero-valued Node with only its kind set; callers fill the fields
# that kind uses (value semantics - each call is a fresh node).
func nodeOf(kind as string) {
    def n as Node;
    $n.kind = $kind;
    return $n;
}

func textNode(s as string) {
    def n as Node init nodeOf("text");
    $n.text = $s;
    return $n;
}

/**
 * A page-break node. Placed in a document tree (typically between the blocks of a
 * hand-assembled book), it makes `renderPdf` start the following content
 * on a fresh page - a lever independent of the level-one-heading page break. The
 * HTML and ANSI renderers ignore it. In Markdown source, a lone
 * `<!-- pagebreak -->` comment parses to the same node.
 * @return {Node} a page_break node
 */
export func pageBreak() as Node {
    return nodeOf("page_break");
}

/**
 * The kind of a node (`"document"`, `"heading"`, `"link"`, `"text"`, ...).
 * @param node {Node} the node
 * @return {string} the node kind
 */
export func typeOf(node as Node) as string {
    return $node.kind;
}

/**
 * A node's direct children.
 * @param node {Node} the node
 * @return {list of Node} the child nodes
 */
export func children(node as Node) as list of Node {
    return $node.children;
}

/**
 * A heading's level (1-6); 0 for any other node.
 * @param node {Node} the node
 * @return {int} the heading level
 */
export func level(node as Node) as int {
    return $node.level;
}

/**
 * The text content of a node: a leaf's own literal text, else the concatenation of
 * its descendants' text - so `text` of a heading (or any container) is its full
 * flattened text, handy for a table of contents.
 * @param node {Node} the node
 * @return {string} the flattened text
 */
export func text(node as Node) as string {
    if (len($node.children) == 0) {
        return $node.text;
    }
    def out as list of string init [];
    for (def c in $node.children) {
        $out[] = text($c);
    }
    return strings.join($out, "");
}

/**
 * A named string attribute of a node: `"href"` / `"title"` (a `link` / `image`),
 * `"lang"` (a `code` block), `"kind"` and `"title"` (an `admonition`: the alert
 * kind, and the custom title or ""), `"align"` (a table `cell`), `"ordered"`
 * ("true" / "false", a `list`), or `"level"` (a heading, as a string). Returns ""
 * for an absent attribute.
 * @param node {Node} the node
 * @param name {string} the attribute name
 * @return {string} the attribute value, or ""
 */
export func attr(node as Node, name as string) as string {
    match ($name) {
        when "href", "url" { return $node.url; }
        when "title" { return $node.title; }
        when "lang", "language" { return $node.lang; }
        when "kind" {
            # The alert kind of an admonition, and only that: on any other node
            # `kind` is not a meaningful attribute (a code block's language is
            # `lang`, which shares the field but answers a different question).
            if ($node.kind == "admonition") {
                return $node.lang;
            }
            return "";
        }
        when "align" { return $node.align; }
        when "ordered" { if ($node.ordered) {
            return "true";
        }
        return "false"; }
        when "level" { return "{$node.level}"; }
        else {
            # Any other name falls back to the extra-attributes map: `id` / `class`
            # and custom `key="value"` from an attribute list, a fenced block's
            # `info`, a task item's `task` / `checked`, a footnote ref's `label` /
            # `number`. Absent -> "".
            if (maps.has($node.attrs, $name)) {
                return $node.attrs[$name];
            }
            return "";
        }
    }
}

# An XPath-ish selector step: a kind name (or "*") plus an optional 1-based index.
def struct MdStep {
    name as string,
    index as int
};

# mdParseSteps splits a "/"-separated selector ("list/item") into steps. A step
# is a name, optionally followed by `[k]` with k a positive integer; any other
# bracket in a step is a kind "doctree" error, not a step that matches nothing.
func mdParseSteps(selector as string) {
    def steps as list of MdStep init [];
    for (def raw in strings.split($selector, "/")) {
        def s as string init strings.trim($raw);
        if (len($s) > 0) {
            def m as regex.Match init regex.find(
                '^([^\[\]]+?)\s*(?:\[\s*([1-9][0-9]{0,17})\s*\])?$',
                $s);
            if ($m.start == -1) {
                treeFail("bad selector step \"" + $s + "\" (want name or name[k], k from 1)");
            }
            def idx as int init 0;
            if ($m.groups[1] != "") {
                $idx = convert.toInt($m.groups[1]);
            }
            $steps[] = MdStep{name: strings.lower($m.groups[0]), index: $idx};
        }
    }
    return $steps;
}

/**
 * Every node matching a `/`-separated `selector` relative to `node`: each step is a
 * kind name, `*` (any kind), or `name[k]` (the k-th such child, 1-based). Steps match
 * direct children. A malformed step (`name[0]`, `name[x]`, an unclosed `[`) is a
 * kind `"doctree"` error.
 * @param node {Node} the node to search under
 * @param selector {string} the selector path (e.g. "list/item")
 * @return {list of Node} the matching nodes (empty if none)
 * @throws {Error} kind "doctree": a malformed selector step
 */
export func findAll(node as Node, selector as string) as list of Node {
    def frontier as list of Node init [$node];
    for (def step in mdParseSteps($selector)) {
        def next as list of Node init [];
        for (def parent in $frontier) {
            def matchNum as int init 0;
            for (def child in $parent.children) {
                if ($step.name == "*" or $child.kind == $step.name) {
                    $matchNum = $matchNum + 1;
                    if ($step.index == 0 or $step.index == $matchNum) {
                        $next[] = $child;
                    }
                }
            }
        }
        $frontier = $next;
    }
    return $frontier;
}

/**
 * The first node matching `selector` (see `findAll`), or an empty node (`typeOf` "")
 * if there is no match.
 * @param node {Node} the node to search under
 * @param selector {string} the selector path
 * @return {Node} the first match, or an empty node
 * @throws {Error} kind "doctree": a malformed selector step
 */
export func get(node as Node, selector as string) as Node {
    def all as list of Node init findAll($node, $selector);
    if (len($all) > 0) {
        return $all[0];
    }
    return nodeOf("");
}

/**
 * Whether any node matches `selector` (see `findAll`).
 * @param node {Node} the node to search under
 * @param selector {string} the selector path
 * @return {bool} true if at least one node matches
 * @throws {Error} kind "doctree": a malformed selector step
 */
export func has(node as Node, selector as string) as bool {
    return len(findAll($node, $selector)) > 0;
}

# --- transforms and the normal form (M31.8) -------------------------

# shell is `n` without its children: the fields a rebuilt node keeps.
func shell(n as Node) as Node {
    return Node{
        kind: $n.kind,
        level: $n.level,
        text: $n.text,
        lang: $n.lang,
        ordered: $n.ordered,
        url: $n.url,
        title: $n.title,
        align: $n.align,
        attrs: $n.attrs,
        children: [],
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
}

func transformAt(n as Node, fn as func(Node) as Node, depth as int) as Node {
    checkDepth($depth);
    def out as Node init shell($n);
    for (def c in $n.children) {
        $out.children[] = transformAt($c, $fn, $depth + 1);
    }
    return $fn($out);
}

/**
 * Rebuild a tree bottom-up. Every node is passed to `fn` once, after its
 * children (post-order), and is replaced by what `fn` returns; the node `fn`
 * sees already holds its children's replacements. Return the node unchanged
 * to keep it. The result is not checked: `toJson` and the renderers check it
 * when it is written.
 * @param tree {Node} the tree
 * @param fn {func(Node) as Node} the replacement of each node
 * @return {Node} the rebuilt tree
 * @throws {Error} kind "limit": a tree deeper than 200 nodes
 * @throws {Error} kind "result": `fn` returned something other than a `Node`
 * @example
 * func demote(n as doctree.Node) as doctree.Node {
 *     if ($n.kind == "heading" and $n.level < 6) {
 *         $n.level = $n.level + 1;
 *     }
 *     return $n;
 * }
 * def lower as doctree.Node init doctree.transform($doc, demote);
 */
export func transform(tree as Node, fn as func(Node) as Node) as Node {
    return transformAt($tree, $fn, 1);
}

# KindHits marks where `transformKinds` has work: whether the node is of one of
# the kinds (`here`), and the hits below it by child position (`kids`, only the
# children that hold one). It is built by a walk that calls no function value,
# so the interpreter passes the tree to it without copying, and the rebuild then
# visits only the paths that lead to a hit.
def struct KindHits {
    here as bool,
    kids as map of int to KindHits
};

func kindHits(n as Node, kinds as map of string to bool, depth as int) as KindHits {
    checkDepth($depth);
    def out as KindHits;
    $out.here = maps.has($kinds, $n.kind);
    def i as int init 0;
    for (def c in $n.children) {
        def h as KindHits init kindHits($c, $kinds, $depth + 1);
        if ($h.here or len($h.kids) > 0) {
            $out.kids[$i] = $h;
        }
        $i = $i + 1;
    }
    return $out;
}

# applyKinds rebuilds the paths `hits` marks: each child that holds a hit first,
# in order, then the node itself when it is of one of the kinds (post-order, as
# transform).
func applyKinds(n as Node, hits as KindHits, fn as func(Node) as Node) as Node {
    def out as Node init $n;
    for (def i in maps.keys($hits.kids)) {
        $out.children[$i] = applyKinds($out.children[$i], $hits.kids[$i], $fn);
    }
    if ($hits.here) {
        return $fn($out);
    }
    return $out;
}

/**
 * Rebuild a tree bottom-up, calling `fn` only on the nodes of the named kinds:
 * `transform` for a function that changes one or two kinds. Nodes are passed
 * in the same order (post-order, each after its children) and replaced by what
 * `fn` returns; a subtree holding none of the kinds is kept as it is, not
 * rebuilt. A node `fn` returns is not passed to it again, whatever its kind.
 * @param tree {Node} the tree
 * @param fn {func(Node) as Node} the replacement of each node of the kinds
 * @param kinds {list of string} the node kinds `fn` is called on
 * @return {Node} the rebuilt tree
 * @throws {Error} kind "value": `kinds` is empty or names a kind that does not
 *   exist
 * @throws {Error} kind "limit": a tree deeper than 200 nodes
 * @throws {Error} kind "result": `fn` returned something other than a `Node`
 * @example
 * func demote(n as doctree.Node) as doctree.Node {
 *     if ($n.level < 6) {
 *         $n.level = $n.level + 1;
 *     }
 *     return $n;
 * }
 * def lower as doctree.Node init doctree.transformKinds($doc, demote, ["heading"]);
 */
export func transformKinds(
    tree as Node,
    fn as func(Node) as Node,
    kinds as list of string) as Node {
    if (len($kinds) == 0) {
        throw Error{kind: "value", message: "doctree: transformKinds needs at least one kind"};
    }
    def set as map of string to bool init {};
    for (def k in $kinds) {
        if (not maps.has(KIND_MODEL, $k)) {
            throw Error{kind: "value", message: "doctree: transformKinds: unknown node kind " + $k};
        }
        $set[$k] = true;
    }
    def hits as KindHits init kindHits($tree, $set, 1);
    if (not $hits.here and len($hits.kids) == 0) {
        return $tree;
    }
    return applyKinds($tree, $hits, $fn);
}

# plainTextNode reports whether `n` is a text node with nothing but its text.
func plainTextNode(n as Node) as bool {
    return $n.kind == "text" and len($n.attrs) == 0 and len($n.children) == 0 and
        $n.level == 0 and $n.lang == "" and not $n.ordered and $n.url == "" and
        $n.title == "" and $n.align == "";
}

# emptyInline reports whether `n` is an inline node that renders as nothing and
# carries nothing: an empty text, or an inline container (`strong`, `span`,
# ...) without children, attributes, target or title.
func emptyInline(n as Node) as bool {
    if (plainTextNode($n)) {
        return $n.text == "";
    }
    if (not maps.has(KIND_MODEL, $n.kind) or KIND_MODEL[$n.kind] != "inline" or
        KIND_CLASS[$n.kind] != "inline") {
        return false;
    }
    return len($n.children) == 0 and len($n.attrs) == 0 and $n.url == "" and
        $n.title == "" and $n.text == "";
}

func normalizeAt(n as Node, depth as int) as Node {
    checkDepth($depth);
    def out as Node init shell($n);
    # Positions say where content was read, not what it is.
    $out.line = 0;
    $out.col = 0;
    # The texts of the run of plain text nodes being read, joined once at its
    # end: grown piece by piece, a long run would be copied at every step.
    def run as list of string init [];
    for (def c in $n.children) {
        if (plainTextNode($c)) {
            checkDepth($depth + 1);
            if ($c.text != "") {
                $run[] = $c.text;
            }
            continue;
        }
        def k as Node init normalizeAt($c, $depth + 1);
        if (emptyInline($k)) {
            continue;
        }
        if (plainTextNode($k)) {
            # A text node that held nothing but empty nodes.
            $run[] = $k.text;
            continue;
        }
        if (len($run) > 0) {
            $out.children[] = textNode(strings.join($run, ""));
            $run = [];
        }
        $out.children[] = $k;
    }
    if (len($run) > 0) {
        $out.children[] = textNode(strings.join($run, ""));
    }
    return $out;
}

/**
 * The normal form of a tree, so two trees with the same content compare with
 * `==`: adjacent plain `text` nodes are joined into one, and empty inline
 * nodes are removed (a `text` of "", an inline container such as `strong` or
 * `span` with no children, attributes, target or title). Text itself is kept
 * as the readers wrote it. Positions (`line`, `col`) are set to 0: the normal
 * form compares content, not where it was read. `normalize(normalize(t)) ==
 * normalize(t)`.
 * @param tree {Node} the tree
 * @return {Node} the tree in normal form
 * @throws {Error} kind "limit": a tree deeper than 200 nodes
 * @example
 * testing.assertTrue(doctree.normalize($a) == doctree.normalize($b));
 */
export func normalize(tree as Node) as Node {
    return normalizeAt($tree, 1);
}

# textSep is what textOf puts between two adjacent children of `parent`: a tab
# between cells, a newline next to any non-inline child, nothing between
# inline nodes.
func textSep(parent as Node, a as Node, b as Node) as string {
    if ($parent.kind == "row") {
        return "\t";
    }
    def inlineA as bool init maps.has(KIND_CLASS, $a.kind) and KIND_CLASS[$a.kind] == "inline";
    def inlineB as bool init maps.has(KIND_CLASS, $b.kind) and KIND_CLASS[$b.kind] == "inline";
    if ($inlineA and $inlineB) {
        return "";
    }
    return "\n";
}

func textOfAt(n as Node, depth as int) as string {
    checkDepth($depth);
    match ($n.kind) {
        when "line_break" { return "\n"; }
        when "html_inline", "html_block", "page_break", "thematic_break",
             "footnote_ref", "citation_ref", "toc" { return ""; }
        when "text", "codespan", "code", "image", "math", "math_inline" { return $n.text; }
    }
    def parts as list of string init [];
    def i as int init 0;
    for (def c in $n.children) {
        if ($i > 0) {
            $parts[] = textSep($n, $n.children[$i - 1], $c);
        }
        $parts[] = textOfAt($c, $depth + 1);
        $i = $i + 1;
    }
    return strings.join($parts, "");
}

/**
 * The plain text of a subtree, as a reader sees it: the text of `text`,
 * `codespan`, `code`, `math` and `math_inline` nodes (TeX source) and an
 * image's alt text, a newline for a `line_break` and between blocks, a tab
 * between the cells of a row. Raw HTML, note references, breaks, rules and a
 * `toc` give nothing; a `ref` gives its children's text. `text` joins every leaf's
 * text with nothing between; this one keeps the words of two blocks apart.
 * @param node {Node} the subtree
 * @return {string} its plain text
 * @throws {Error} kind "limit": a tree deeper than 200 nodes
 * @example
 * io.printf("%s\n", doctree.textOf(markdown.parse("# Title\n\nOne *two*.\n")));
 * # Title
 * # One two.
 */
export func textOf(node as Node) as string {
    return textOfAt($node, 1);
}

# --- the JSON form (toJson / fromJson) ------------------------------

# The format version: the `"doctree"` member of every JSON form. `fromJson`
# reads every version from 1 up to this one and refuses a newer one, so a later
# change to `Node` cannot be misread; `toJson` writes the oldest version that
# holds the tree. A new kind or member is a new version, entered in KIND_SINCE
# or MEMBER_SINCE; a version is never changed after its release.
def const JSON_VERSION as int init 2;
# The version that introduced a kind or a node member; one not listed is
# version 1.
def const KIND_SINCE as map of string to int init {
    "math": 2,
    "math_inline": 2,
    "underline": 2,
    "toc": 2,
    "ref": 2
};
def const MEMBER_SINCE as map of string to int init {"line": 2, "col": 2, "meta": 2};
# The version that introduced a KNOWN_ATTRS rule ("kind name"); one not listed
# is version 1. A rule applies to documents of its version and later only, so
# an older document whose attribute predates the rule still reads. A rule on a
# kind that came with the rule (`toc depth`) needs no entry: no older document
# holds the kind.
def const ATTR_SINCE as map of string to int init {};
# Caps on a tree written or read as JSON: its nesting depth in nodes (the root is
# depth 1) and its node count. Kind "limit" past either.
def const MAX_JSON_DEPTH as int init 200;
def const MAX_JSON_NODES as int init 500000;

# What each kind may hold: "none", "inline" (inline nodes), "block" (blocks
# only: the containers ANSI and PDF lay out block by block), "flow" (blocks and
# inline nodes), "figure" (flow plus `caption` / `legend`), or the
# space-separated kinds a structural node holds. A kind not in this map is
# refused, so a tree read from a file holds nothing a reader or a renderer
# does not know.
def const KIND_MODEL as map of string to string init {
    "document": "block",
    "heading": "inline",
    "paragraph": "inline",
    "code": "none",
    "list": "item",
    "item": "flow",
    "definition_list": "def_term def_desc",
    "def_term": "inline",
    "def_desc": "flow",
    "table": "row",
    "row": "cell",
    "cell": "flow",
    "quote": "block",
    "admonition": "block",
    "thematic_break": "none",
    "html_block": "none",
    "page_break": "none",
    "line_block": "line line_block",
    "line": "inline",
    "footnote": "flow",
    "citation": "flow",
    "figure": "figure",
    "caption": "inline",
    "legend": "flow",
    "topic": "block",
    "rubric": "inline",
    "container": "flow",
    "math": "none",
    "toc": "none",
    "text": "none",
    "codespan": "none",
    "strong": "inline",
    "emphasis": "inline",
    "strikethrough": "inline",
    "highlight": "inline",
    "subscript": "inline",
    "superscript": "inline",
    "link": "inline",
    "image": "none",
    "line_break": "none",
    "html_inline": "none",
    "footnote_ref": "none",
    "citation_ref": "none",
    "span": "inline",
    "cite": "inline",
    "abbr": "inline",
    "math_inline": "none",
    "underline": "inline",
    "ref": "inline"
};

# Each kind's class: "block", "inline", or "placed" for the kinds that only
# appear inside one parent kind (`item` in a `list`, ...) and `document`, which
# only appears as the root.
def const KIND_CLASS as map of string to string init {
    "document": "placed",
    "item": "placed",
    "def_term": "placed",
    "def_desc": "placed",
    "row": "placed",
    "cell": "placed",
    "line": "placed",
    "caption": "placed",
    "legend": "placed",
    "heading": "block",
    "paragraph": "block",
    "code": "block",
    "list": "block",
    "definition_list": "block",
    "table": "block",
    "quote": "block",
    "admonition": "block",
    "thematic_break": "block",
    "html_block": "block",
    "page_break": "block",
    "line_block": "block",
    "footnote": "block",
    "citation": "block",
    "figure": "block",
    "topic": "block",
    "rubric": "block",
    "container": "block",
    "math": "block",
    "toc": "block",
    "text": "inline",
    "codespan": "inline",
    "strong": "inline",
    "emphasis": "inline",
    "strikethrough": "inline",
    "highlight": "inline",
    "subscript": "inline",
    "superscript": "inline",
    "link": "inline",
    "image": "inline",
    "line_break": "inline",
    "html_inline": "inline",
    "footnote_ref": "inline",
    "citation_ref": "inline",
    "span": "inline",
    "cite": "inline",
    "abbr": "inline",
    "math_inline": "inline",
    "underline": "inline",
    "ref": "inline"
};

# The values a node's `align` may take ("none" is a Markdown column without one).
def const ALIGNS as map of string to bool init {
    "": true,
    "none": true,
    "left": true,
    "right": true,
    "center": true
};

# The values an `align` attribute may take. HTML writes it as the attribute
# and XHTML as `style="text-align: ..."`, so any other value is refused by
# fromJson / toJson and dropped by the HTML renderers: it cannot carry CSS.
def const ATTR_ALIGNS as map of string to bool init {
    "left": true,
    "right": true,
    "center": true,
    "justify": true
};

# The attributes a renderer reads as more than text, keyed "kind name", and
# the pattern a value must match: a list's `start` and `enumtype`, a table's
# `headerRows`, a cell's spans, a task item's flags, a contents list's depth.
def const KNOWN_ATTRS as map of string to string init {
    "list start": '^[0-9]{1,9}$',
    "list enumtype": '^[1aAiI]$',
    "table headerRows": '^[0-9]{1,9}$',
    "cell colspan": '^([1-9][0-9]{0,2}|1000)$',
    "cell rowspan": '^([1-9][0-9]{0,2}|1000)$',
    "item task": '^(true|false)$',
    "item checked": '^(true|false)$',
    "toc depth": '^[1-6]$'
};

# What each KNOWN_ATTRS pattern means, for the message.
def const KNOWN_ATTR_RULE as map of string to string init {
    "list start": "a number of 1-9 digits",
    "list enumtype": "1, a, A, i or I",
    "table headerRows": "a number of 1-9 digits",
    "cell colspan": "a number 1-1000",
    "cell rowspan": "a number 1-1000",
    "item task": "true or false",
    "item checked": "true or false",
    "toc depth": "a heading level 1-6"
};

# sinceIn is the format version `table` (KIND_SINCE, MEMBER_SINCE, ATTR_SINCE)
# gives `name`: 1 when it is not listed.
func sinceIn(name as string, table as map of string to int) as int {
    if (maps.has($table, $name)) {
        return $table[$name];
    }
    return 1;
}

# attrRuleApplies reports whether the KNOWN_ATTRS rule `key` holds in a
# document of format `version`, `since` giving each rule's version.
func attrRuleApplies(key as string, version as int, since as map of string to int) as bool {
    return maps.has(KNOWN_ATTRS, $key) and sinceIn($key, $since) <= $version;
}

# checkAttrs refuses an attribute a renderer reads whose value it does not take,
# by the rules of format `version`. The node's JSON Pointer is `parent` + `at`.
func checkAttrs(n as Node, parent as string, at as string, version as int) {
    for (def name in $n.attrs) {
        def v as string init $n.attrs[$name];
        def p as string init "/attrs/" + jsonPointerToken($name);
        if (strings.lower($name) == "align" and not maps.has(ATTR_ALIGNS, $v)) {
            jsonFail(
                $parent + $at + $p,
                "align must be left, right, center or justify, got \"" + $v + "\"");
        }
        def key as string init $n.kind + " " + $name;
        if (attrRuleApplies($key, $version, ATTR_SINCE) and
            not regex.matches(KNOWN_ATTRS[$key], $v)) {
            jsonFail(
                $parent + $at + $p,
                "must be " + KNOWN_ATTR_RULE[$key] + ", got \"" + $v + "\"");
        }
    }
}

# The JSON type of each member of a node object.
def const MEMBER_TYPE as map of string to string init {
    "kind": "string",
    "level": "int",
    "text": "string",
    "lang": "string",
    "ordered": "bool",
    "url": "string",
    "title": "string",
    "align": "string",
    "attrs": "map",
    "children": "list",
    "line": "int",
    "col": "int",
    "meta": "map"
};

# The JSON type of each member of a node's `meta` object.
def const META_TYPE as map of string to string init {
    "title": "string",
    "subtitle": "string",
    "authors": "list",
    "date": "string",
    "lang": "string",
    "keywords": "list",
    "extra": "map"
};

func jsonFail(where as string, msg as string) {
    treeFail("doctree JSON: " + $where + ": " + $msg);
}

# childFits reports whether a node of `model` may hold a child of `kind`, whose
# class is `cls`.
func childFits(model as string, cls as string, kind as string) as bool {
    match ($model) {
        when "none" { return false; }
        when "inline" { return $cls == "inline"; }
        when "block" { return $cls == "block"; }
        when "flow" { return $cls != "placed"; }
        when "figure" { return $cls != "placed" or $kind == "caption" or $kind == "legend"; }
        else { return strings.contains(" " + $model + " ", " " + $kind + " "); }
    }
}

# refTarget reports whether `url` is what a `ref` points with: `#` and an id.
func refTarget(url as string) as bool {
    return len($url) > 1 and strings.startsWith($url, "#");
}

# refRule is the message for a `ref` whose `url` is not `#` and an id.
func refRule(url as string) as string {
    return "a ref's url must be # and an id, got \"" + $url + "\"";
}

# checkShape checks one node's own fields and its children's kinds (not their
# subtrees). The node's JSON Pointer, for the message, is `parent` + `at`: the
# two are joined only for a message, as a deep tree's pointers are long.
func checkShape(n as Node, parent as string, at as string, version as int) {
    if (not maps.has(KIND_MODEL, $n.kind)) {
        jsonFail($parent + $at, "unknown kind \"" + $n.kind + "\"");
    }
    if ($n.kind == "heading") {
        if ($n.level < 1 or $n.level > 6) {
            jsonFail($parent + $at, "a heading's level must be 1-6, got {$n.level}");
        }
    } elseif ($n.level < 0) {
        jsonFail($parent + $at, "level must not be negative, got {$n.level}");
    } elseif ($n.level != 0 and $version >= 2) {
        # Version 1 documents of 0.29.0 carry rst's source line there.
        jsonFail($parent + $at, "only a heading has a level, got {$n.level}");
    }
    if ($n.line < 0 or $n.col < 0) {
        jsonFail($parent + $at, "line and col must not be negative, got {$n.line}:{$n.col}");
    }
    if ($n.kind != "document" and metaSet($n.meta)) {
        jsonFail($parent + $at, "only a document has meta");
    }
    if (len($n.meta.extra) > 0 and maps.has($n.meta.extra, "")) {
        jsonFail($parent + $at + "/meta/extra", "a key must not be empty");
    }
    if (not maps.has(ALIGNS, $n.align)) {
        jsonFail(
            $parent + $at,
            "align must be left, right, center, none or empty, got \"" + $n.align + "\"");
    }
    if (len($n.attrs) > 0) {
        checkAttrs($n, $parent, $at, $version);
    }
    if ($n.kind == "ref" and not refTarget($n.url)) {
        jsonFail($parent + $at + "/url", refRule($n.url));
    }
    def model as string init KIND_MODEL[$n.kind];
    def i as int init 0;
    for (def c in $n.children) {
        # A child of an unknown kind is reported by its own check.
        if (maps.has(KIND_CLASS, $c.kind) and not childFits($model, KIND_CLASS[$c.kind], $c.kind)) {
            jsonFail(
                $parent + $at + "/children/{$i}",
                "a \"" + $n.kind + "\" node cannot hold a \"" + $c.kind + "\"");
        }
        $i = $i + 1;
    }
}

# checkDepth throws kind "limit" for a node past MAX_JSON_DEPTH.
func checkDepth(depth as int) {
    if ($depth > MAX_JSON_DEPTH) {
        throw Error{
            kind: "limit",
            message: "doctree: tree nests deeper than {MAX_JSON_DEPTH} nodes"
        };
    }
}

# checkCaps throws kind "limit" for a node past MAX_JSON_DEPTH or past the node
# budget left.
func checkCaps(depth as int, budget as int) {
    checkDepth($depth);
    if ($budget < 1) {
        throw Error{kind: "limit", message: "doctree: tree has more than {MAX_JSON_NODES} nodes"};
    }
}

# checkTree checks every node under `n` (at `depth`, its JSON Pointer `parent`
# + `at`) by the rules of format `version` and returns how many there are; past
# `budget` nodes or MAX_JSON_DEPTH it throws kind "limit".
func checkTree(
    n as Node,
    parent as string,
    at as string,
    depth as int,
    budget as int,
    version as int) as int {
    checkCaps($depth, $budget);
    checkShape($n, $parent, $at, $version);
    def used as int init 1;
    if (len($n.children) == 0) {
        return $used;
    }
    def here as string init $parent + $at;
    def i as int init 0;
    for (def c in $n.children) {
        $used = $used +
            checkTree($c, $here, "/children/{$i}", $depth + 1, $budget - $used, $version);
        $i = $i + 1;
    }
    return $used;
}

# checkRootKind refuses a kind that only appears inside its parent as the root.
func checkRootKind(kind as string) {
    if ($kind != "document" and maps.has(KIND_CLASS, $kind) and KIND_CLASS[$kind] == "placed") {
        jsonFail("/root", "a \"" + $kind + "\" node cannot be the root");
    }
}

# kindSince is the format version that introduced `kind`.
func kindSince(kind as string) as int {
    return sinceIn($kind, KIND_SINCE);
}

# memberSince is the format version that introduced the node member `name`.
func memberSince(name as string) as int {
    return sinceIn($name, MEMBER_SINCE);
}

# memberWritten reports whether `toJson` writes the member `name` of `n`: one
# not at its zero value.
func memberWritten(n as Node, name as string) as bool {
    match ($name) {
        when "level" { return $n.level != 0; }
        when "text" { return $n.text != ""; }
        when "lang" { return $n.lang != ""; }
        when "ordered" { return $n.ordered; }
        when "url" { return $n.url != ""; }
        when "title" { return $n.title != ""; }
        when "align" { return $n.align != ""; }
        when "attrs" { return len($n.attrs) > 0; }
        when "children" { return len($n.children) > 0; }
        when "line" { return $n.line != 0; }
        when "col" { return $n.col != 0; }
        when "meta" { return metaSet($n.meta); }
    }
    return true;
}

# formatVersion is the oldest format version that holds `n` and its subtree:
# the newest of its kind's and its written members' versions. An attribute
# never raises it: an older reader takes any attribute value.
func formatVersion(n as Node) as int {
    return formatVersionAt($n, 1);
}

func formatVersionAt(n as Node, depth as int) as int {
    checkDepth($depth);
    def v as int init kindSince($n.kind);
    for (def name in MEMBER_SINCE) {
        if (MEMBER_SINCE[$name] > $v and memberWritten($n, $name)) {
            $v = MEMBER_SINCE[$name];
        }
    }
    for (def c in $n.children) {
        def cv as int init formatVersionAt($c, $depth + 1);
        if ($cv > $v) {
            $v = $cv;
        }
    }
    return $v;
}

# The caps of `json.decode`, which `fromJson` reads through: the value nodes one
# decode materialises and the container nesting, per binary (the TinyGo build's
# are lower). `toJson` holds its output to them, so what it writes reads back.
def const JSON_VALUES_GO as int init 2097152;
def const JSON_VALUES_TINY as int init 262144;
def const JSON_LEVELS_GO as int init 1000;
def const JSON_LEVELS_TINY as int init 64;

# jsonCost is how many JSON values the node at `depth` (the root is 1) and its
# subtree write; a node whose containers nest past `levels` throws kind "limit".
# The node's object is at nesting level 2 * depth (the outer object is level 1),
# its `attrs` object and `children` array one deeper.
func jsonCost(n as Node, depth as int, levels as int) as int {
    def cost as int init 2;
    def level as int init 2 * $depth;
    for (def written in [$n.level != 0, $n.text != "", $n.lang != "", $n.ordered]) {
        if ($written) {
            $cost = $cost + 1;
        }
    }
    for (def written in [$n.url != "", $n.title != "", $n.align != "", $n.line != 0, $n.col != 0]) {
        if ($written) {
            $cost = $cost + 1;
        }
    }
    if (len($n.attrs) > 0) {
        $cost = $cost + 1 + len($n.attrs);
        $level = 2 * $depth + 1;
    }
    if (metaSet($n.meta)) {
        $cost = $cost + metaCost($n.meta);
        # The meta object, its lists and its `extra` object one deeper.
        $level = 2 * $depth + 1;
        if (len($n.meta.authors) > 0 or len($n.meta.keywords) > 0 or len($n.meta.extra) > 0) {
            $level = 2 * $depth + 2;
        }
    }
    if (len($n.children) > 0) {
        $cost = $cost + 1;
        $level = math.max($level, 2 * $depth + 1);
        for (def c in $n.children) {
            $cost = $cost + jsonCost($c, $depth + 1, $levels);
        }
    }
    if ($level > $levels) {
        throw Error{
            kind: "limit",
            message: "doctree JSON: tree nests deeper than json.decode reads back " +
                "({$levels} levels)"
        };
    }
    return $cost;
}

# metaCost is how many JSON values a set `meta` member writes: its object, a
# value per string set, a list or object plus its items.
func metaCost(m as Meta) as int {
    def cost as int init 1;
    for (def s in [$m.title, $m.subtitle, $m.date, $m.lang]) {
        if ($s != "") {
            $cost = $cost + 1;
        }
    }
    for (def count in [len($m.authors), len($m.keywords), len($m.extra)]) {
        if ($count > 0) {
            $cost = $cost + 1 + $count;
        }
    }
    return $cost;
}

# checkJsonCaps throws kind "limit" when the JSON form of `doc` would pass a
# `json.decode` cap of this binary, so `fromJson` could not read it back.
func checkJsonCaps(doc as Node) {
    def values as int init JSON_VALUES_GO;
    def levels as int init JSON_LEVELS_GO;
    if (meta.BUILD == "tinygo") {
        $values = JSON_VALUES_TINY;
        $levels = JSON_LEVELS_TINY;
    }
    # The outer object and its "doctree" member, then the root's subtree.
    def cost as int init 2 + jsonCost($doc, 1, $levels);
    if ($cost > $values) {
        throw Error{
            kind: "limit",
            message: "doctree JSON: tree writes {$cost} JSON values, more than " +
                "json.decode reads back ({$values})"
        };
    }
}

# nodeJson builds the JSON object of `n` and its subtree. A node's members are
# few, so each is a `json.set`; a container is built in one step from its
# members (`json.map`, `json.list`), sharing the subtrees rather than copying.
func nodeJson(n as Node) as json.Value {
    def v as json.Value init json.set(json.map(), "/kind", $n.kind);
    if ($n.line != 0) {
        $v = json.set($v, "/line", $n.line);
    }
    if ($n.col != 0) {
        $v = json.set($v, "/col", $n.col);
    }
    if ($n.level != 0) {
        $v = json.set($v, "/level", $n.level);
    }
    if ($n.text != "") {
        $v = json.set($v, "/text", $n.text);
    }
    if ($n.lang != "") {
        $v = json.set($v, "/lang", $n.lang);
    }
    if ($n.ordered) {
        $v = json.set($v, "/ordered", true);
    }
    if ($n.url != "") {
        $v = json.set($v, "/url", $n.url);
    }
    if ($n.title != "") {
        $v = json.set($v, "/title", $n.title);
    }
    if ($n.align != "") {
        $v = json.set($v, "/align", $n.align);
    }
    if (metaSet($n.meta)) {
        $v = json.set($v, "/meta", metaJson($n.meta));
    }
    if (len($n.attrs) > 0) {
        def kv as map of string to string init {};
        for (def k in lists.sort(maps.keys($n.attrs))) {
            $kv[$k] = $n.attrs[$k];
        }
        $v = json.set($v, "/attrs", json.map($kv));
    }
    if (len($n.children) > 0) {
        def kids as list of json.Value init [];
        for (def c in $n.children) {
            $kids[] = nodeJson($c);
        }
        $v = json.set($v, "/children", json.list($kids));
    }
    return $v;
}

# metaJson is the JSON object of a document's metadata: the fields it sets,
# `extra`'s keys sorted.
func metaJson(m as Meta) as json.Value {
    def v as json.Value init json.map();
    if ($m.title != "") {
        $v = json.set($v, "/title", $m.title);
    }
    if ($m.subtitle != "") {
        $v = json.set($v, "/subtitle", $m.subtitle);
    }
    if (len($m.authors) > 0) {
        $v = json.set($v, "/authors", json.list($m.authors));
    }
    if ($m.date != "") {
        $v = json.set($v, "/date", $m.date);
    }
    if ($m.lang != "") {
        $v = json.set($v, "/lang", $m.lang);
    }
    if (len($m.keywords) > 0) {
        $v = json.set($v, "/keywords", json.list($m.keywords));
    }
    if (len($m.extra) > 0) {
        def kv as map of string to string init {};
        for (def k in lists.sort(maps.keys($m.extra))) {
            $kv[$k] = $m.extra[$k];
        }
        $v = json.set($v, "/extra", json.map($kv));
    }
    return $v;
}

/**
 * The tree as a JSON value: `{"doctree": VERSION, "root": NODE}`, VERSION the
 * oldest format version that holds the tree, each node an
 * object with its `kind` and the fields it sets (a field at its zero value is
 * left out; `attrs` keys sorted), its children under `"children"`.
 * `json.encode` gives its text (one line), and `fromJson` reads it back to an
 * equal tree. The tree is checked first by the rules `fromJson` applies, and
 * the value is held to the `json.decode` caps, so its text always decodes on
 * the same binary.
 * @param doc {Node} the tree (usually a `document`)
 * @return {json.Value} the JSON form
 * @throws {Error} kind "doctree": an unknown kind, a child its parent cannot
 *   hold, a kind that cannot be the root, a bad `level` or `align`, a
 *   negative `line` or `col`, a `meta` outside the document root, a malformed
 *   attribute a renderer reads (`start`, `enumtype`, `headerRows`, `colspan`,
 *   `rowspan`, `task`, `checked`, `align`, a `toc`'s `depth`), a `ref` whose
 *   `url` is not `#` and an id
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000, or one whose JSON form passes a `json.decode` cap (2,097,152 values
 *   and 1000 levels; 262,144 and 64 on `jennifer-tiny`)
 * @example
 * fs.writeString("doc.json", json.encode(doctree.toJson($doc)));
 */
export func toJson(doc as Node) as json.Value {
    checkRootKind($doc.kind);
    # Checked by the rules of the version it is written as, so it reads back.
    def version as int init formatVersion($doc);
    checkTree($doc, "", "/root", 1, MAX_JSON_NODES, $version);
    checkJsonCaps($doc);
    def out as json.Value init json.set(json.map(), "/doctree", $version);
    return json.set($out, "/root", nodeJson($doc));
}

# readAttrs reads a node's `attrs` object, whose every value must be a string.
func readAttrs(v as json.Value, where as string) as map of string to string {
    def out as map of string to string init {};
    for (def name in json.keys($v)) {
        def p as string init "/" + jsonPointerToken($name);
        if (json.typeOf($v, $p) != "string") {
            jsonFail($where + $p, "an attribute must be a string, got " + json.typeOf($v, $p));
        }
        $out[$name] = json.asString($v, $p);
    }
    return $out;
}

# readStrings reads a list of strings at `where`.
func readStrings(v as json.Value, where as string) as list of string {
    def out as list of string init [];
    def count as int init json.length($v);
    for (def i as int init 0; $i < $count; $i = $i + 1) {
        def p as string init "/{$i}";
        if (json.typeOf($v, $p) != "string") {
            jsonFail($where + $p, "must be string, got " + json.typeOf($v, $p));
        }
        $out[] = json.asString($v, $p);
    }
    return $out;
}

# readMeta reads a document's `meta` object (its JSON Pointer `where`): only
# the Meta field names, each of its type, lists of strings, `extra` an object
# of strings.
func readMeta(v as json.Value, where as string) as Meta {
    def out as Meta;
    for (def key in json.keys($v)) {
        def p as string init "/" + jsonPointerToken($key);
        if (not maps.has(META_TYPE, $key)) {
            jsonFail($where, "unknown member \"" + $key + "\"");
        }
        def t as string init json.typeOf($v, $p);
        if ($t != META_TYPE[$key]) {
            jsonFail($where + $p, "must be " + META_TYPE[$key] + ", got " + $t);
        }
        match ($key) {
            when "title" { $out.title = json.asString($v, $p); }
            when "subtitle" { $out.subtitle = json.asString($v, $p); }
            when "authors" { $out.authors = readStrings(json.get($v, $p), $where + $p); }
            when "date" { $out.date = json.asString($v, $p); }
            when "lang" { $out.lang = json.asString($v, $p); }
            when "keywords" { $out.keywords = readStrings(json.get($v, $p), $where + $p); }
            when "extra" { $out.extra = readAttrs(json.get($v, $p), $where + $p); }
        }
    }
    return $out;
}

# countJson counts the nodes of the JSON tree `v` (at `depth`) by its `children`
# arrays alone, before any of it is read, so a tree past the caps is refused
# (kind "limit") before it is built. What is not a well-formed node counts as
# one and is reported when read.
func countJson(v as json.Value, depth as int, budget as int) as int {
    checkCaps($depth, $budget);
    def used as int init 1;
    if (json.typeOf($v) == "map" and json.typeOf($v, "/children") == "list") {
        def count as int init json.length($v, "/children");
        for (def i as int init 0; $i < $count; $i = $i + 1) {
            $used = $used + countJson(json.get($v, "/children/{$i}"), $depth + 1, $budget - $used);
        }
    }
    return $used;
}

# readInt reads the int member `p` of `v`; one past 64 bits is a kind "doctree"
# error, not the kind "json" json.asInt throws. `base` + `p` is its JSON
# Pointer, for the message.
func readInt(v as json.Value, p as string, base as string) as int {
    try {
        return json.asInt($v, $p);
    } catch (e) {
        if ($e.kind == "json") {
            jsonFail($base + $p, "integer out of range");
        }
        throw $e;
    }
}

# readNode builds the node `v` at `depth`, checking each member's type and, once
# its children are read, its shape; past MAX_JSON_DEPTH it throws kind "limit".
# Its JSON Pointer, for a message, is `parent` + `at`, joined only when needed.
# Each child is appended as it is read, so no subtree is copied again on the
# way up.
func readNode(
    v as json.Value,
    parent as string,
    at as string,
    depth as int,
    version as int) as Node {
    checkDepth($depth);
    if (json.typeOf($v) != "map") {
        jsonFail($parent + $at, "a node must be an object, got " + json.typeOf($v));
    }
    def out as Node;
    def hasKind as bool init false;
    for (def key in json.keys($v)) {
        def p as string init "/" + $key;
        if (not maps.has(MEMBER_TYPE, $key)) {
            jsonFail($parent + $at, "unknown member \"" + $key + "\"");
        }
        def since as int init memberSince($key);
        if ($since > $version) {
            jsonFail(
                $parent + $at,
                "member \"" + $key + "\" needs format version {$since}, " +
                    "the document is version {$version}");
        }
        def t as string init json.typeOf($v, $p);
        if ($t != MEMBER_TYPE[$key]) {
            jsonFail($parent + $at + $p, "must be " + MEMBER_TYPE[$key] + ", got " + $t);
        }
        match ($key) {
            when "kind" {
                $out.kind = json.asString($v, $p);
                $hasKind = true;
            }
            when "level" { $out.level = readInt($v, $p, $parent + $at); }
            when "text" { $out.text = json.asString($v, $p); }
            when "lang" { $out.lang = json.asString($v, $p); }
            when "ordered" { $out.ordered = json.asBool($v, $p); }
            when "url" { $out.url = json.asString($v, $p); }
            when "title" { $out.title = json.asString($v, $p); }
            when "align" { $out.align = json.asString($v, $p); }
            when "attrs" { $out.attrs = readAttrs(json.get($v, $p), $parent + $at + $p); }
            when "line" { $out.line = readInt($v, $p, $parent + $at); }
            when "col" { $out.col = readInt($v, $p, $parent + $at); }
            when "meta" { $out.meta = readMeta(json.get($v, $p), $parent + $at + $p); }
            when "children" {
                def count as int init json.length($v, $p);
                def here as string init $parent + $at;
                for (def i as int init 0; $i < $count; $i = $i + 1) {
                    def kid as string init "/children/{$i}";
                    $out.children[] = readNode(
                        json.get($v, $kid),
                        $here,
                        $kid,
                        $depth + 1,
                        $version);
                }
            }
        }
    }
    if (not $hasKind) {
        jsonFail($parent + $at, "a node needs a kind");
    }
    def kindVersion as int init kindSince($out.kind);
    if ($kindVersion > $version) {
        jsonFail(
            $parent + $at,
            "kind \"" + $out.kind + "\" needs format version {$kindVersion}, " +
                "the document is version {$version}");
    }
    checkShape($out, $parent, $at, $version);
    return $out;
}

# jsonPointerToken escapes a key for a JSON Pointer (RFC 6901): `~` and `/`.
func jsonPointerToken(key as string) as string {
    return strings.replace(strings.replace($key, "~", "~0"), "/", "~1");
}

/**
 * Read a tree back from the JSON form `toJson` returns (text from
 * `json.decode`, whose errors are kind "json"). The reading is strict:
 * an unknown member or kind, a member of the wrong type, a child its parent
 * cannot hold (a `list` holds `item`s, a `paragraph` inline nodes, a `document`
 * blocks, ...), a heading's `level` other than 1-6 (another kind's other
 * than 0 from version 2 on), a negative `line` or `col`, a `meta` outside
 * the `document` root or with a member of the wrong type, an `align` or an
 * attribute a renderer reads with a value it does not take, a `ref` whose
 * `url` is not `#` and an id, a format
 * version newer than this module reads (2), or a kind or member newer than
 * the document's own version is an error. Every older version is read.
 * Members at their zero value may be written or left out.
 * @param doc {json.Value} the JSON form
 * @return {Node} the tree
 * @throws {Error} kind "doctree": an integer past 64 bits, or a tree that
 *   breaks the rules above (the message names the node by its JSON Pointer)
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000, counted before any node is built
 * @example
 * def back as doctree.Node init doctree.fromJson(json.decode(fs.readString("doc.json")));
 */
export func fromJson(doc as json.Value) as Node {
    if (json.typeOf($doc) != "map") {
        jsonFail("", "must be an object, got " + json.typeOf($doc));
    }
    for (def key in json.keys($doc)) {
        if ($key != "doctree" and $key != "root") {
            jsonFail("", "unknown member \"" + $key + "\"");
        }
    }
    if (json.typeOf($doc, "/doctree") != "int") {
        jsonFail("/doctree", "format version must be an integer 1-{JSON_VERSION}");
    }
    def version as int init readInt($doc, "/doctree", "");
    if ($version < 1 or $version > JSON_VERSION) {
        jsonFail("/doctree", "format version must be 1-{JSON_VERSION}, got {$version}");
    }
    if (not json.has($doc, "/root")) {
        jsonFail("", "no root");
    }
    def root as json.Value init json.get($doc, "/root");
    countJson($root, 1, MAX_JSON_NODES);
    def got as Node init readNode($root, "", "/root", 1, $version);
    checkRootKind($got.kind);
    return $got;
}

# --- generated content: contents lists and cross-references (M31.25) -

# One heading a `toc` lists: its level, its `id` ("" for none), its text,
# its number ("" for none).
def struct TocEntry {
    level as int,
    id as string,
    title as string,
    number as string
};

# What `toc` and `ref` nodes need from the whole tree, gathered in one walk:
# every heading in document order, and the text each `id` shows (a heading's
# title, a figure's caption, a table's title; "" for another node).
def struct GenIndex {
    headings as list of TocEntry,
    targets as map of string to string
};

# The items of one level of a contents list, and the entry after them.
def struct TocBuilt {
    items as list of Node,
    next as int
};

# hasGenerated reports whether a subtree holds a `toc` or a `ref`: a read-only
# walk, so a tree without either is rendered as it is, not rebuilt.
func hasGenerated(n as Node) as bool {
    if ($n.kind == "toc" or $n.kind == "ref") {
        return true;
    }
    for (def c in $n.children) {
        if (hasGenerated($c)) {
            return true;
        }
    }
    return false;
}

func blocksHaveGenerated(blocks as list of Node) as bool {
    for (def b in $blocks) {
        if (hasGenerated($b)) {
            return true;
        }
    }
    return false;
}

# lineText is a node's plain text on one line, its white space collapsed.
func lineText(n as Node) as string {
    return strings.trim(regex.replace('\s+', textOf($n), " "));
}

# targetText is the text a `ref` to `n` shows when it has no children: a
# numbered target's label (refLabel), else its title.
func targetText(n as Node) as string {
    def label as string init refLabel($n);
    if ($label != "") {
        return $label;
    }
    match ($n.kind) {
        when "heading" { return lineText($n); }
        when "table" { return $n.title; }
        when "figure" {
            for (def c in $n.children) {
                if ($c.kind == "caption") {
                    return lineText($c);
                }
            }
        }
    }
    return "";
}

# isDocumentTitle reports whether `n` is a heading marked as the document's
# title (class `title`, as rst marks its promoted title), which a `toc` leaves
# out, as docutils does.
func isDocumentTitle(n as Node) as bool {
    if (not maps.has($n.attrs, "class")) {
        return false;
    }
    return regex.matches('(^|\s)title(\s|$)', $n.attrs["class"]);
}

# indexInto adds `n` and its subtree to the index; of two nodes with one `id`
# the first is the target. A document title is a target but no toc entry.
func indexInto(gi as GenIndex, n as Node) as GenIndex {
    if ($n.kind == "heading" and not isDocumentTitle($n)) {
        def id as string init "";
        if (maps.has($n.attrs, "id")) {
            $id = $n.attrs["id"];
        }
        $gi.headings[] = TocEntry{
            level: $n.level,
            id: $id,
            title: lineText($n),
            number: numberOf($n)
        };
    }
    if (maps.has($n.attrs, "id") and not maps.has($gi.targets, $n.attrs["id"])) {
        $gi.targets[$n.attrs["id"]] = targetText($n);
    }
    for (def c in $n.children) {
        $gi = indexInto($gi, $c);
    }
    return $gi;
}

# tocLabel is one entry of a contents list: a link to the heading when
# `links` is set and the heading has an id, else its text; its number in
# front (numberedInline).
func tocLabel(e as TocEntry, links as bool) as list of Node {
    def shown as list of Node init numberedInline($e.number, [textNode($e.title)]);
    if (not $links or $e.id == "") {
        return $shown;
    }
    def l as Node init nodeOf("link");
    $l.url = "#" + $e.id;
    $l.children = $shown;
    return [$l];
}

# tocItems builds the items for the entries from `at` on that are deeper than
# `parent`: an entry deeper than the one before it opens a nested list under
# that one's item, whatever levels it skips.
func tocItems(entries as list of TocEntry, at as int, parent as int, links as bool) as TocBuilt {
    def out as TocBuilt init TocBuilt{items: [], next: $at};
    while ($out.next < len($entries) and $entries[$out.next].level > $parent) {
        def e as TocEntry init $entries[$out.next];
        def item as Node init nodeOf("item");
        $item.children = tocLabel($e, $links);
        $out.next = $out.next + 1;
        if ($out.next < len($entries) and $entries[$out.next].level > $e.level) {
            def sub as TocBuilt init tocItems($entries, $out.next, $e.level, $links);
            def nested as Node init nodeOf("list");
            $nested.children = $sub.items;
            $item.children[] = $nested;
            $out.next = $sub.next;
        }
        $out.items[] = $item;
    }
    return $out;
}

# tocDepth is the deepest heading level a `toc` lists: its `depth`, else 6.
# checkRender has refused any other value.
func tocDepth(n as Node) as int {
    if (maps.has($n.attrs, "depth")) {
        return convert.toInt($n.attrs["depth"]);
    }
    return 6;
}

# How many entries the contents lists of a rendered tree may hold together, and
# how many characters their titles and the texts of its `ref` nodes: each `toc`
# repeats every heading, each empty `ref` its target's text.
def const MAX_TOC_ENTRIES as int init 50000;
def const MAX_GENERATED_TEXT as int init 16777216;

# How many headings have a level up to each depth (0-6, by index), and the
# characters of their titles and numbers.
def struct TocTotals {
    entries as list of int,
    chars as list of int
};

func tocTotals(gi as GenIndex) as TocTotals {
    def t as TocTotals init TocTotals{entries: [0, 0, 0, 0, 0, 0, 0], chars: [0, 0, 0, 0, 0, 0, 0]};
    for (def e in $gi.headings) {
        $t.entries[$e.level] = $t.entries[$e.level] + 1;
        $t.chars[$e.level] = $t.chars[$e.level] + len($e.title) + len($e.number);
    }
    for (def d in 1..7) {
        $t.entries[$d] = $t.entries[$d] + $t.entries[$d - 1];
        $t.chars[$d] = $t.chars[$d] + $t.chars[$d - 1];
    }
    return $t;
}

# What the `toc` and `ref` nodes of a tree come to when filled in.
def struct GenCost {
    entries as int,
    chars as int
};

# generatedCost adds what `n` and its subtree generate to `cost` and throws
# kind "limit" past the caps, before anything is built.
func generatedCost(cost as GenCost, n as Node, gi as GenIndex, t as TocTotals) as GenCost {
    if ($n.kind == "toc") {
        def depth as int init tocDepth($n);
        $cost.entries = $cost.entries + $t.entries[$depth];
        $cost.chars = $cost.chars + $t.chars[$depth];
    } elseif ($n.kind == "ref" and len($n.children) == 0) {
        $cost.chars = $cost.chars + len(maps.get($gi.targets, fragmentId($n.url[1..]), ""));
    }
    if ($cost.entries > MAX_TOC_ENTRIES) {
        throw Error{
            kind: "limit",
            message: "doctree: contents lists hold more than {MAX_TOC_ENTRIES} entries"
        };
    }
    if ($cost.chars > MAX_GENERATED_TEXT) {
        throw Error{
            kind: "limit",
            message: "doctree: contents lists and references hold more than " +
                "{MAX_GENERATED_TEXT} characters"
        };
    }
    for (def c in $n.children) {
        $cost = generatedCost($cost, $c, $gi, $t);
    }
    return $cost;
}

# resolvedToc is a `toc` holding its contents list (none for a document
# without headings down to its depth), which the renderers draw.
func resolvedToc(n as Node, gi as GenIndex, links as bool) as Node {
    def depth as int init tocDepth($n);
    def entries as list of TocEntry init [];
    for (def e in $gi.headings) {
        if ($e.level <= $depth) {
            $entries[] = $e;
        }
    }
    if (len($entries) > 0) {
        def items as Node init nodeOf("list");
        $items.children = tocItems($entries, 0, 0, $links).items;
        $n.children = [$items];
    }
    return $n;
}

# resolvedRef is a `ref` holding what it shows: its children, else its
# target's text (its `#id` for a target without one). A `ref` whose target is
# not in the tree comes back with no `url` and its `#id` as text, which the
# renderers write as plain text.
func resolvedRef(n as Node, gi as GenIndex) as Node {
    def id as string init fragmentId($n.url[1..]);
    if (not maps.has($gi.targets, $id)) {
        def missing as Node init nodeOf("ref");
        $missing.children = [textNode($n.url)];
        return $missing;
    }
    if (len($n.children) == 0) {
        def shown as string init $gi.targets[$id];
        if ($shown == "") {
            $shown = $n.url;
        }
        $n.children = [textNode($shown)];
    }
    return $n;
}

func resolveAt(n as Node, gi as GenIndex, links as bool) as Node {
    if ($n.kind == "toc") {
        return resolvedToc($n, $gi, $links);
    }
    if (len($n.children) == 0) {
        if ($n.kind == "ref") {
            return resolvedRef($n, $gi);
        }
        return $n;
    }
    def out as Node init shell($n);
    for (def c in $n.children) {
        $out.children[] = resolveAt($c, $gi, $links);
    }
    if ($out.kind == "ref") {
        return resolvedRef($out, $gi);
    }
    return $out;
}

# resolveGenerated fills in the `toc` and `ref` nodes of the top-level blocks
# of a tree: each `toc` gets its contents list (of links when `links` is set),
# each `ref` the text it shows. The renderers draw the result; it is not a
# tree the JSON form takes. One index serves every node, and the tree is
# rebuilt once.
func resolveGenerated(blocks as list of Node, links as bool) as list of Node {
    def gi as GenIndex init GenIndex{headings: [], targets: {}};
    for (def b in $blocks) {
        $gi = indexInto($gi, $b);
    }
    def totals as TocTotals init tocTotals($gi);
    def cost as GenCost init GenCost{entries: 0, chars: 0};
    for (def b in $blocks) {
        $cost = generatedCost($cost, $b, $gi, $totals);
    }
    def out as list of Node init [];
    for (def b in $blocks) {
        $out[] = resolveAt($b, $gi, $links);
    }
    return $out;
}

# --- HTML helpers shared by the node renderer ----------------------

# safeHref returns url when it is safe in an href or src - http / https / mailto
# or a scheme-less reference - and "#" otherwise (javascript:, data:, ...). The
# allowlist is html.safeUrl's, so the policy has one home.
func safeHref(url as string) {
    return html.safeUrl($url);
}

# mdAttrSafe gates which custom `{key=value}` attributes from a `{...}` list reach
# the HTML output. Rendering is safe by default, so only a fixed allowlist of
# presentational / semantic names (plus the data-* and aria-* families) is
# emitted. Everything else is dropped - crucially the `on*` event handlers and
# `style`, which pass html.attr's name-shape check yet would let untrusted
# Markdown forge a live event handler (`![x](u){onerror="..."}`) or inject CSS.
func mdAttrSafe(name as string) {
    # The name must be a valid HTML attribute name (ASCII letter start, then
    # letters / digits / hyphen) - the exact shape html.attr enforces. An
    # untrusted `{...}` key like `data-x"y` or `data-é` passed the data- / aria-
    # prefix check but then made html.attr throw, aborting the render; it is dropped
    # here instead. Checked on the original name the renderer would emit.
    if (not regex.matches("^[A-Za-z][A-Za-z0-9-]*$", $name)) {
        return false;
    }
    def n as string init strings.lower($name);
    if (strings.startsWith($n, "data-") or strings.startsWith($n, "aria-")) {
        return true;
    }
    def allow as list of string init [
        "id",
        "class",
        "title",
        "width",
        "height",
        "align",
        "dir",
        "lang",
        "role",
        "target",
        "rel",
        "colspan",
        "rowspan",
        "scope",
        "headers"
    ];
    return lists.contains($allow, $n);
}

# mdAttrsToHtml renders a node's attribute-list attrs (id / class / custom key=val
# from a `{...}`) as html attributes, id then class then the rest in the map's
# order. Custom keys are filtered through mdAttrSafe so a `{...}` list cannot
# introduce an unsafe attribute into the safe-by-default output, and an `align`
# outside ATTR_ALIGNS is dropped. Names are written in lower case, as HTML
# matches them; of two keys that differ only in case the first is kept, so no
# attribute is written twice.
func mdAttrsToHtml(node as Node) {
    def out as list of html.Attr init [];
    def seen as map of string to bool init {};
    for (def first in ["id", "class"]) {
        if (maps.has($node.attrs, $first)) {
            $out[] = html.attr($first, $node.attrs[$first]);
            $seen[$first] = true;
        }
    }
    for (def k in maps.keys($node.attrs)) {
        def name as string init strings.lower($k);
        def v as string init $node.attrs[$k];
        if (not maps.has($seen, $name) and mdAttrSafe($k) and
            ($name != "align" or maps.has(ATTR_ALIGNS, $v))) {
            $out[] = html.attr($name, $v);
            $seen[$name] = true;
        }
    }
    return $out;
}

# newAttrs is the attrs of `extra` whose name `base` does not hold: an attribute
# the renderer set from a node field (a link's `href` / `title`, an image's
# `src` / `alt` / `title`) wins over the same name in `attrs`.
func newAttrs(base as list of html.Attr, extra as list of html.Attr) {
    def names as map of string to bool init {};
    for (def a in $base) {
        $names[$a.name] = true;
    }
    def out as list of html.Attr init [];
    for (def a in $extra) {
        if (not maps.has($names, $a.name)) {
            $out[] = $a;
        }
    }
    return $out;
}

# imageNode builds an `<img>`: the src through the same scheme allowlist as a
# link href, the alt and title as escaped attributes.
func imageNode(alt as string, url as string, title as string, extra as list of html.Attr) {
    def attrs as list of html.Attr init [];
    $attrs[] = html.attr("src", safeHref($url));
    $attrs[] = html.attr("alt", $alt);
    if (not ($title == "")) {
        $attrs[] = html.attr("title", $title);
    }
    for (def a in newAttrs($attrs, $extra)) {
        $attrs[] = $a;
    }
    def noKids as list of html.Node init [];
    return html.element("img", $attrs, $noKids);
}

# --- shared tree helpers (block kinds, attributes, lists, tables) ----

# The node kinds that render as blocks. A container whose children mix inline
# and block nodes (an `item`, a `def_desc`, a `cell`, a `footnote`) renders each
# child by this test, so a list item can hold paragraphs, code and nested lists
# as well as a run of inline text.
def const BLOCK_KINDS as list of string init [
    "heading",
    "paragraph",
    "code",
    "list",
    "definition_list",
    "table",
    "quote",
    "admonition",
    "thematic_break",
    "html_block",
    "page_break",
    "line_block",
    "footnote",
    "citation",
    "figure",
    "topic",
    "rubric",
    "container",
    "math",
    "toc"
];

func isBlockKind(kind as string) {
    return lists.contains(BLOCK_KINDS, $kind);
}

func hasBlockChild(n as Node) {
    for (def c in $n.children) {
        if (isBlockKind($c.kind)) {
            return true;
        }
    }
    return false;
}

# blockify groups each run of inline children into a paragraph, so a renderer
# that lays out blocks one after another (ANSI, PDF) can take mixed content.
func blockify(ns as list of Node) {
    def out as list of Node init [];
    def run as list of Node init [];
    for (def c in $ns) {
        if (isBlockKind($c.kind)) {
            if (len($run) > 0) {
                def p as Node init nodeOf("paragraph");
                $p.children = $run;
                $out[] = $p;
                $run = [];
            }
            $out[] = $c;
        } else {
            $run[] = $c;
        }
    }
    if (len($run) > 0) {
        def p as Node init nodeOf("paragraph");
        $p.children = $run;
        $out[] = $p;
    }
    return $out;
}

# spaced is `s` with its line ends and tabs as spaces, as HTML reads them.
func spaced(s as string) as string {
    if (not regex.matches('[\t\n\f\r]', $s)) {
        return $s;
    }
    return regex.replace('[ \t\n\f\r]+', $s, " ");
}

# plainText is a node's text for a renderer that can only draw a flat string
# (a PDF heading or table cell, a text cell): blocks, list items and the like
# are joined by a space, so two paragraphs in a cell do not run together the
# way `text` (which joins with "") would, and a line break is a space. Code
# keeps its lines.
func plainText(n as Node) {
    if (len($n.children) == 0) {
        if ($n.kind == "line_break") {
            return " ";
        }
        if (maps.has(LINE_KINDS, $n.kind)) {
            return $n.text;
        }
        return spaced($n.text);
    }
    def parts as list of string init [];
    def between as string init "";
    for (def c in $n.children) {
        if (not maps.has(KIND_CLASS, $c.kind) or KIND_CLASS[$c.kind] != "inline") {
            $between = " ";
        }
        $parts[] = plainText($c);
    }
    return strings.join($parts, $between);
}

# The leaves whose text is made of lines.
def const LINE_KINDS as map of string to bool init {"code": true, "math": true, "html_block": true};

# withNodeAttrs adds a node's own attributes (`id`, `class`, the allowlisted
# rest - see mdAttrSafe) to the attributes a renderer built for its element. A
# `class` on both is merged into one ("admonition admonition-note extra"), and
# `id` / `class` come first. Any other name the renderer set (`role`, `title`,
# `align`, `start`, ...) wins over the same name in `attrs`, so no attribute is
# written twice. A node with no attributes returns `base` as is.
func withNodeAttrs(base as list of html.Attr, node as Node) {
    def extra as list of html.Attr init mdAttrsToHtml($node);
    if (len($extra) == 0) {
        return $base;
    }
    def cls as string init "";
    def id as string init "";
    def rest as list of html.Attr init [];
    def names as map of string to bool init {};
    for (def a in $base) {
        if ($a.name == "class") {
            $cls = $a.value;
        } else {
            $rest[] = $a;
            $names[$a.name] = true;
        }
    }
    for (def a in $extra) {
        if (maps.has($names, $a.name)) {
            continue;
        }
        if ($a.name == "class") {
            if ($cls == "") {
                $cls = $a.value;
            } else {
                $cls = $cls + " " + $a.value;
            }
        } elseif ($a.name == "id") {
            $id = $a.value;
        } else {
            $rest[] = $a;
        }
    }
    def out as list of html.Attr init [];
    if ($id != "") {
        $out[] = html.attr("id", $id);
    }
    if ($cls != "") {
        $out[] = html.attr("class", $cls);
    }
    for (def a in $rest) {
        $out[] = $a;
    }
    return $out;
}

# smallIntAttr reads a non-negative integer attribute (a list's `start`, a
# table's `headerRows`), or `dflt` when it is absent or not a plain number - a
# hand-built tree cannot make a renderer throw through a malformed attribute.
func smallIntAttr(n as Node, name as string, dflt as int) {
    if (not maps.has($n.attrs, $name)) {
        return $dflt;
    }
    def v as string init $n.attrs[$name];
    if (not regex.matches('^[0-9]{1,9}$', $v)) {
        return $dflt;
    }
    return convert.toInt($v);
}

# listEnumType is an ordered list's numbering style: "1" (the default), "a" /
# "A" (letters) or "i" / "I" (roman numerals), from the `enumtype` attribute.
func listEnumType(n as Node) {
    def t as string init attr($n, "enumtype");
    if ($t == "a" or $t == "A" or $t == "i" or $t == "I") {
        return $t;
    }
    return "1";
}

# romanOf writes 1..3999 as a lower-case roman numeral ("" outside that range).
func romanOf(n as int) {
    if ($n < 1 or $n > 3999) {
        return "";
    }
    def vals as list of int init [1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1];
    def syms as list of string init [
        "m",
        "cm",
        "d",
        "cd",
        "c",
        "xc",
        "l",
        "xl",
        "x",
        "ix",
        "v",
        "iv",
        "i"
    ];
    def out as list of string init [];
    def rest as int init $n;
    def i as int init 0;
    while ($rest > 0) {
        while ($rest >= $vals[$i]) {
            $out[] = $syms[$i];
            $rest = $rest - $vals[$i];
        }
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# lettersOf writes n >= 1 as bijective base-26 letters: a..z, aa, ab, ...
func lettersOf(n as int) {
    def out as list of string init [];
    def rest as int init $n;
    while ($rest > 0) {
        def d as int init ($rest - 1) % 26;
        $out[] = convert.fromCodepoint(97 + $d);
        $rest = ($rest - 1) // 26;
    }
    return strings.join(lists.reverse($out), "");
}

# enumMarker is the number an ordered-list item shows in the ANSI and PDF
# renderers (HTML leaves it to the browser through `start` / `type`). A value
# outside what letters or numerals can write falls back to digits.
func enumMarker(enumType as string, n as int) {
    if ($n >= 1) {
        match ($enumType) {
            when "a" { return lettersOf($n); }
            when "A" { return strings.upper(lettersOf($n)); }
            when "i" {
                if ($n <= 3999) {
                    return romanOf($n);
                }
            }
            when "I" {
                if ($n <= 3999) {
                    return strings.upper(romanOf($n));
                }
            }
        }
    }
    return "{$n}";
}

# headerRowCount is how many leading rows of a table are its header: the
# `headerRows` attribute when set (0 for a table without a header), else 1 (the
# GFM shape).
func headerRowCount(n as Node) {
    return smallIntAttr($n, "headerRows", 1);
}

# The most empty cells the ANSI and PDF renderers add to lay a table out as a
# rectangular grid: the slots a span covers and the padding of a row shorter
# than the widest. A real table needs a handful; a tree of absurd spans or one
# very wide row over many short ones is a kind "limit" error instead of a grid
# allocated without bound.
def const MAX_GRID_BLANKS as int init 50000;

# spanOf is a cell's `colspan` / `rowspan` as the grid uses it: 1 when absent
# or malformed, at most 1000 (HTML's own colspan cap).
func spanOf(cell as Node, name as string) as int {
    def v as int init smallIntAttr($cell, $name, 1);
    if ($v < 1) {
        return 1;
    }
    if ($v > 1000) {
        return 1000;
    }
    return $v;
}

# gridFail throws the MAX_GRID_BLANKS error.
func gridFail() {
    throw Error{
        kind: "limit",
        message: "doctree: laying the table out as a grid needs more than " +
            "{MAX_GRID_BLANKS} empty cells (spans and short rows)"
    };
}

# gridWidth is how many columns gridRows lays a table out in, found without
# building the grid; it throws kind "limit" (gridFail) as soon as the empty
# cells the grid needs pass MAX_GRID_BLANKS, so its own work stays bounded.
func gridWidth(table as Node) as int {
    def pending as list of int init [];
    def width as int init 0;
    def blanks as int init 0;
    def cells as int init 0;
    for (def row in $table.children) {
        def col as int init 0;
        for (def cell in $row.children) {
            while ($col < len($pending) and $pending[$col] > 0) {
                $pending[$col] = $pending[$col] - 1;
                $col = $col + 1;
                $blanks = $blanks + 1;
            }
            def cs as int init spanOf($cell, "colspan");
            def rs as int init spanOf($cell, "rowspan");
            $blanks = $blanks + $cs - 1;
            if ($blanks > MAX_GRID_BLANKS) {
                gridFail();
            }
            while (len($pending) < $col + $cs) {
                $pending[] = 0;
            }
            for (def k in 0..$cs) {
                $pending[$col + $k] = $rs - 1;
            }
            $col = $col + $cs;
            $cells = $cells + 1;
        }
        while ($col < len($pending)) {
            if ($pending[$col] > 0) {
                $pending[$col] = $pending[$col] - 1;
            }
            $col = $col + 1;
            $blanks = $blanks + 1;
            if ($blanks > MAX_GRID_BLANKS) {
                gridFail();
            }
        }
        if ($col > $width) {
            $width = $col;
        }
    }
    # Every slot of the finished grid that no cell fills is empty.
    if ($width * len($table.children) - $cells > MAX_GRID_BLANKS) {
        gridFail();
    }
    return $width;
}

# gridRows lays a table's rows out as a rectangular grid for the renderers that
# draw fixed columns (ANSI, PDF): a cell with `colspan` / `rowspan` keeps its
# content in its first slot and the slots it covers become empty cells, so the
# columns line up. HTML keeps the spans themselves. Each grid row is padded to
# the widest row with empty cells. A span is capped at 1000 and the empty cells
# at MAX_GRID_BLANKS (kind "limit", checked by gridWidth before anything is
# built), so a hand-built tree cannot make this allocate without bound.
func gridRows(table as Node) {
    gridWidth($table);
    def grid as list of list of Node init [];
    # pending[c] is how many more rows column c is covered by a rowspan above.
    def pending as list of int init [];
    def blank as Node init nodeOf("cell");
    def width as int init 0;
    for (def row in $table.children) {
        def out as list of Node init [];
        def col as int init 0;
        for (def cell in $row.children) {
            # Skip the slots a rowspan from an earlier row still covers.
            while ($col < len($pending) and $pending[$col] > 0) {
                $out[] = $blank;
                $pending[$col] = $pending[$col] - 1;
                $col = $col + 1;
            }
            def cs as int init spanOf($cell, "colspan");
            def rs as int init spanOf($cell, "rowspan");
            # The cell fills its first slot; the rest of its span is empty.
            $out[] = $cell;
            for (def k in 1..$cs) {
                $out[] = $blank;
            }
            while (len($pending) < $col + $cs) {
                $pending[] = 0;
            }
            for (def k in 0..$cs) {
                $pending[$col + $k] = $rs - 1;
            }
            $col = $col + $cs;
        }
        # Trailing slots still covered from above.
        while ($col < len($pending)) {
            if ($pending[$col] > 0) {
                $pending[$col] = $pending[$col] - 1;
            }
            $out[] = $blank;
            $col = $col + 1;
        }
        if (len($out) > $width) {
            $width = len($out);
        }
        $grid[] = $out;
    }
    for (def r in 0..len($grid)) {
        while (len($grid[$r]) < $width) {
            $grid[$r][] = $blank;
        }
    }
    return $grid;
}

# gridTable rebuilds a table node from gridRows, so the ANSI and PDF table code
# keeps working on plain rows of cells.
func gridTable(table as Node) {
    def out as Node init $table;
    def rows as list of Node init [];
    for (def cells in gridRows($table)) {
        def r as Node init nodeOf("row");
        $r.children = $cells;
        $rows[] = $r;
    }
    $out.children = $rows;
    return $out;
}

# hasSpans reports whether any cell of a table spans rows or columns.
func hasSpans(table as Node) {
    for (def row in $table.children) {
        for (def cell in $row.children) {
            if (maps.has($cell.attrs, "colspan") or maps.has($cell.attrs, "rowspan")) {
                return true;
            }
        }
    }
    return false;
}

# noteLabel is how a footnote or citation shows its label: in brackets.
func noteLabel(n as Node) {
    def label as string init attr($n, "label");
    if ($n.kind == "footnote_ref" or $n.kind == "citation_ref") {
        $label = $n.text;
    }
    return "[" + $label + "]";
}

# indentLines prefixes every line of s with `prefix`. Lines collect and join
# once: growing a string with `+` per line is O(N^2) over the block's size.
func indentLines(s as string, prefix as string) {
    def out as list of string init [];
    def first as bool init true;
    for (def line in strings.split($s, "\n")) {
        if (not $first) {
            $out[] = "\n";
        }
        $first = false;
        $out[] = $prefix + $line;
    }
    return strings.join($out, "");
}

# isWideRune approximates the Unicode East-Asian Width "W"/"F" categories plus
# the common emoji blocks - the code points a terminal renders two columns wide.
func isWideRune(cp as int) {
    # The ranges below span 0x1100..0x3FFFD; every script below Han / fullwidth
    # (Latin, Greek, Cyrillic, etc. - the common case) exits on the first guard
    # instead of evaluating the whole range chain.
    if ($cp < 0x1100 or $cp > 0x3FFFD) {
        return false;
    }
    return ($cp >= 0x1100 and $cp <= 0x115F) or ($cp >= 0x2E80 and $cp <= 0x303E) or
        ($cp >= 0x3041 and $cp <= 0x33FF) or ($cp >= 0x3400 and $cp <= 0x4DBF) or
        ($cp >= 0x4E00 and $cp <= 0x9FFF) or ($cp >= 0xA000 and $cp <= 0xA4CF) or
        ($cp >= 0xAC00 and $cp <= 0xD7A3) or ($cp >= 0xF900 and $cp <= 0xFAFF) or
        ($cp >= 0xFE30 and $cp <= 0xFE4F) or ($cp >= 0xFF00 and $cp <= 0xFF60) or
        ($cp >= 0xFFE0 and $cp <= 0xFFE6) or ($cp >= 0x1F300 and $cp <= 0x1FAFF) or
        ($cp >= 0x20000 and $cp <= 0x3FFFD);
}

# displayWidth is the terminal column width of s: East-Asian wide / fullwidth
# runes occupy two columns, so a table built from CJK / emoji cells aligns
# instead of running one column short per wide rune. Pure ASCII (the common
# cell) returns its rune count directly - one Go check, no per-rune loop.
func displayWidth(s as string) {
    if (encoding.isAscii(encoding.encode("utf-8", $s))) {
        return len($s);
    }
    def w as int init 0;
    for (def ch in strings.chars($s)) {
        if (isWideRune(convert.toCodepoint($ch))) {
            $w = $w + 2;
        } else {
            $w = $w + 1;
        }
    }
    return $w;
}

# padCell pads `styled` (whose visible width is `plain`) to `width` per
# alignment.
func padCell(styled as string, plain as int, width as int, align as string) {
    def gap as int init $width - $plain;
    if ($gap <= 0) {
        return $styled;
    }
    if ($align == "right") {
        return strings.replicate(" ", $gap) + $styled;
    }
    if ($align == "center") {
        def left as int init $gap // 2;
        return strings.replicate(" ", $left) + $styled + strings.replicate(" ", $gap - $left);
    }
    return $styled + strings.replicate(" ", $gap);
}

# ansiDivider renders the `---+---` rule under the header row.
func ansiDivider(widths as list of int) {
    def parts as list of string init [];
    def i as int init 0;
    while ($i < len($widths)) {
        $parts[] = strings.replicate("-", $widths[$i]);
        $i = $i + 1;
    }
    return strings.join($parts, "-+-");
}

# inlineNodeToHtml maps one inline Node to an html node (the inline model is flat,
# so a `strong` / `emphasis` / `link` carries its text in a single `text` child).
func inlineNodeToHtml(n as Node, allowRaw as bool) {
    match ($n.kind) {
        when "text" { return html.text($n.text); }
        when "html_inline" {
            # Raw inline HTML from the source: escaped unless the caller trusts
            # the document (allowRawHtml), like an html_block.
            if ($allowRaw) {
                return html.raw($n.text);
            }
            return html.text($n.text);
        }
        when "line_break" {
            def noKids as list of html.Node init [];
            return html.element("br", [], $noKids);
        }
        when "codespan" {
            def codeText as list of html.Node init [html.text($n.text)];
            return html.element("code", withNodeAttrs([], $n), $codeText);
        }
        when "footnote_ref", "citation_ref" {
            # A reference to a footnote or citation: a bracketed label linking to
            # the note, carrying its own `id` so the note can link back.
            def refAttrs as list of html.Attr init [
                html.attr("class", strings.replace($n.kind, "_ref", "-reference")),
                html.attr("href", safeHref($n.url))
            ];
            if ($n.kind == "footnote_ref") {
                $refAttrs[] = html.attr("role", "doc-noteref");
            }
            def refText as list of html.Node init [html.text(noteLabel($n))];
            return html.element("a", withNodeAttrs($refAttrs, $n), $refText);
        }
        when "span" {
            return html.element(
                "span",
                withNodeAttrs([], $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "cite" {
            return html.element(
                "cite",
                withNodeAttrs([], $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "abbr" {
            def abbrAttrs as list of html.Attr init [];
            if ($n.title != "") {
                $abbrAttrs[] = html.attr("title", $n.title);
            }
            return html.element(
                "abbr",
                withNodeAttrs($abbrAttrs, $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "strong" {
            return html.element("strong", [], inlineNodesToHtml($n.children, $allowRaw));
        }
        when "emphasis" {
            def kids as list of html.Node init inlineNodesToHtml($n.children, $allowRaw);
            return html.element("em", [], $kids);
        }
        when "strikethrough" {
            return html.element("del", [], inlineNodesToHtml($n.children, $allowRaw));
        }
        when "highlight" {
            return html.element("mark", [], inlineNodesToHtml($n.children, $allowRaw));
        }
        when "subscript" {
            return html.element("sub", [], inlineNodesToHtml($n.children, $allowRaw));
        }
        when "superscript" {
            return html.element("sup", [], inlineNodesToHtml($n.children, $allowRaw));
        }
        when "underline" {
            def under as list of html.Node init inlineNodesToHtml($n.children, $allowRaw);
            return html.element("u", [], $under);
        }
        when "math_inline" {
            # The TeX source, escaped, between `\(` and `\)`: the delimiters a
            # client-side renderer (KaTeX's auto-render, MathJax) finds.
            def mathAttrs as list of html.Attr init [html.attr("class", "math")];
            def mathText as list of html.Node init [html.text("\\(" + $n.text + "\\)")];
            return html.element("span", withNodeAttrs($mathAttrs, $n), $mathText);
        }
        when "ref" {
            # Resolved by resolveGenerated: no url is a target not in the tree,
            # written as the plain text it holds.
            if ($n.url == "") {
                return html.text(text($n));
            }
            def refAttrs as list of html.Attr init [html.attr("href", safeHref($n.url))];
            return html.element(
                "a",
                withNodeAttrs($refAttrs, $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "link" {
            def attrs as list of html.Attr init [];
            $attrs[] = html.attr("href", safeHref($n.url));
            if (not ($n.title == "")) {
                $attrs[] = html.attr("title", $n.title);
            }
            # `{.class key="v"}` attributes from an attribute list; `href` and
            # the `title` field win over the same names there.
            for (def a in newAttrs($attrs, mdAttrsToHtml($n))) {
                $attrs[] = $a;
            }
            return html.element("a", $attrs, inlineNodesToHtml($n.children, $allowRaw));
        }
        when "image" { return imageNode($n.text, $n.url, $n.title, mdAttrsToHtml($n)); }
        else { return html.text(text($n)); }
    }
}

func inlineNodesToHtml(ns as list of Node, allowRaw as bool) {
    def out as list of html.Node init [];
    for (def c in $ns) {
        $out[] = inlineNodeToHtml($c, $allowRaw);
    }
    return $out;
}

# listNodeToHtml renders a `list` node: each `item`'s children are inline nodes plus
# an optional nested `list` (rendered as a child `<ul>` / `<ol>` inside the `<li>`).
func listNodeToHtml(n as Node, allowRaw as bool) {
    def lis as list of html.Node init [];
    for (def item in $n.children) {
        def kids as list of html.Node init [];
        def liAttrs as list of html.Attr init [];
        # GFM task list item: a disabled checkbox before the content, and a
        # `task-list-item` class on the <li> (what GFM and its stylesheets use).
        if (attr($item, "task") == "true") {
            $liAttrs[] = html.attr("class", "task-list-item");
            def box as list of html.Attr init [
                html.attr("type", "checkbox"),
                html.boolAttr("disabled")
            ];
            if (attr($item, "checked") == "true") {
                $box[] = html.boolAttr("checked");
            }
            $kids[] = html.element("input", $box, []);
            $kids[] = html.text(" ");
        }
        for (def c in mixedToHtml($item.children, $allowRaw)) {
            $kids[] = $c;
        }
        $lis[] = html.element("li", withNodeAttrs($liAttrs, $item), $kids);
    }
    if ($n.ordered) {
        # A list that does not count from 1, or counts in letters / numerals,
        # says so through the HTML `start` / `type` attributes.
        def olAttrs as list of html.Attr init [];
        def start as int init smallIntAttr($n, "start", 1);
        if ($start != 1) {
            $olAttrs[] = html.attr("start", "{$start}");
        }
        def et as string init listEnumType($n);
        if ($et != "1") {
            $olAttrs[] = html.attr("type", $et);
        }
        return html.element("ol", withNodeAttrs($olAttrs, $n), $lis);
    }
    return html.element("ul", withNodeAttrs([], $n), $lis);
}

# mixedToHtml renders a container's children, each as a block or an inline node
# by its kind, so an item / description / cell can hold paragraphs and code as
# well as inline text.
func mixedToHtml(ns as list of Node, allowRaw as bool) {
    def out as list of html.Node init [];
    for (def c in $ns) {
        if (isBlockKind($c.kind)) {
            $out[] = nodeToHtml($c, $allowRaw);
        } else {
            $out[] = inlineNodeToHtml($c, $allowRaw);
        }
    }
    return $out;
}

# tableCellToHtml builds a `th` / `td` with the cell's content and an `align`
# attribute (omitted when unset / "none"); `colspan` / `rowspan` and the other
# allowlisted attributes come from the cell's attrs.
func tableCellToHtml(tag as string, cell as Node, allowRaw as bool) {
    def attrs as list of html.Attr init [];
    if (maps.has(ATTR_ALIGNS, $cell.align)) {
        $attrs[] = html.attr("align", $cell.align);
    }
    return html.element($tag, withNodeAttrs($attrs, $cell), mixedToHtml($cell.children, $allowRaw));
}

func tableRowToHtml(tag as string, row as Node, allowRaw as bool) {
    def tds as list of html.Node init [];
    for (def cell in $row.children) {
        $tds[] = tableCellToHtml($tag, $cell, $allowRaw);
    }
    return html.element("tr", withNodeAttrs([], $row), $tds);
}

# capitalise upper-cases the first rune of a word, which is all the five kind
# names need: they are ASCII and one word each.
func capitalise(word as string) {
    if ($word == "") {
        return "";
    }
    return strings.upper($word[..1]) +
        $word[1..];
}

# alertLabel is what an admonition is called: the author's own title when the
# marker carried one, else the kind's name. The renderers that draw chrome in
# one language use this; `renderPdfDoc` takes a translation table instead, since
# the caller laying out a book knows what language it is in.
func alertLabel(n as Node) {
    if ($n.title != "") {
        return $n.title;
    }
    return capitalise($n.lang);
}

func tableNodeToHtml(n as Node, allowRaw as bool) {
    def head as list of html.Node init [];
    def body as list of html.Node init [];
    def headRows as int init headerRowCount($n);
    def r as int init 0;
    for (def row in $n.children) {
        if ($r < $headRows) {
            $head[] = tableRowToHtml("th", $row, $allowRaw);
        } else {
            $body[] = tableRowToHtml("td", $row, $allowRaw);
        }
        $r = $r + 1;
    }
    def parts as list of html.Node init [];
    # A table's `title` (an rST list-table / csv-table title) is its caption,
    # after its number's label.
    def capLabel as string init captionLabel($n, $n.title != "");
    if ($n.title != "" or $capLabel != "") {
        def capNodes as list of Node init [];
        if ($n.title != "") {
            $capNodes = [textNode($n.title)];
        }
        $parts[] = html.element(
            "caption",
            [],
            inlineNodesToHtml(numberedInline($capLabel, $capNodes), false));
    }
    # A table declared without a header (`headerRows` "0") has no <thead>.
    if ($headRows > 0) {
        $parts[] = html.element("thead", [], $head);
    }
    $parts[] = html.element("tbody", [], $body);
    return html.element("table", withNodeAttrs([], $n), $parts);
}

# lineBlockToHtml renders a line block: each `line` a <div class="line"> (an
# empty one holds a <br> so it keeps its height), a nested `line_block` an
# indented block of its own.
func lineBlockToHtml(n as Node, allowRaw as bool) {
    def kids as list of html.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "line_block") {
            $kids[] = lineBlockToHtml($c, $allowRaw);
        } else {
            def lineKids as list of html.Node init inlineNodesToHtml($c.children, $allowRaw);
            if (len($lineKids) == 0) {
                def noKids as list of html.Node init [];
                $lineKids[] = html.element("br", [], $noKids);
            }
            def lineAttrs as list of html.Attr init [html.attr("class", "line")];
            $kids[] = html.element("div", withNodeAttrs($lineAttrs, $c), $lineKids);
        }
    }
    def attrs as list of html.Attr init [html.attr("class", "line-block")];
    return html.element("div", withNodeAttrs($attrs, $n), $kids);
}

# noteToHtml renders a footnote or citation as an <aside>: the bracketed label
# first (a link back to the first reference when `backref` names one), then the
# note's content.
func noteToHtml(n as Node, allowRaw as bool) {
    def labelKids as list of html.Node init [];
    def backref as string init attr($n, "backref");
    if ($backref != "") {
        def backAttrs as list of html.Attr init [
            html.attr("role", "doc-backlink"),
            html.attr("href", safeHref("#" + $backref))
        ];
        def backText as list of html.Node init [html.text(noteLabel($n))];
        $labelKids[] = html.element("a", $backAttrs, $backText);
    } else {
        $labelKids[] = html.text(noteLabel($n));
    }
    def labelAttrs as list of html.Attr init [html.attr("class", "label")];
    def kids as list of html.Node init [html.element("span", $labelAttrs, $labelKids)];
    for (def c in mixedToHtml($n.children, $allowRaw)) {
        $kids[] = $c;
    }
    def attrs as list of html.Attr init [html.attr("class", $n.kind)];
    if ($n.kind == "footnote") {
        $attrs[] = html.attr("role", "doc-footnote");
    }
    return html.element("aside", withNodeAttrs($attrs, $n), $kids);
}

# figureToHtml renders a figure: its image, then a <figcaption> holding the
# caption paragraph and any legend.
func figureToHtml(n as Node, allowRaw as bool) {
    def kids as list of html.Node init [];
    def capKids as list of html.Node init [];
    # The number's label opens the first caption, or is one of its own.
    def label as string init captionLabel($n, hasCaption($n));
    if ($label != "" and not hasCaption($n)) {
        $capKids[] = html.element("p", [], inlineNodesToHtml(numberSpan($label, false), false));
    }
    for (def c in $n.children) {
        match ($c.kind) {
            when "caption" {
                $capKids[] = html.element(
                    "p",
                    withNodeAttrs([], $c),
                    inlineNodesToHtml(numberedInline($label, $c.children), $allowRaw));
                $label = "";
            }
            when "legend" {
                def legAttrs as list of html.Attr init [html.attr("class", "legend")];
                $capKids[] = html.element(
                    "div",
                    withNodeAttrs($legAttrs, $c),
                    mixedToHtml($c.children, $allowRaw));
            }
            else {
                if (isBlockKind($c.kind)) {
                    $kids[] = nodeToHtml($c, $allowRaw);
                } else {
                    $kids[] = inlineNodeToHtml($c, $allowRaw);
                }
            }
        }
    }
    if (len($capKids) > 0) {
        $kids[] = html.element("figcaption", [], $capKids);
    }
    return html.element("figure", withNodeAttrs([], $n), $kids);
}

# nodeToHtml renders one block Node to an html node.
func nodeToHtml(n as Node, allowRaw as bool) {
    match ($n.kind) {
        when "heading" {
            def tag as string init "h{$n.level}";
            return html.element(
                $tag,
                mdAttrsToHtml($n),
                inlineNodesToHtml(numberedInline(numberOf($n), $n.children), $allowRaw));
        }
        when "paragraph" {
            return html.element(
                "p",
                withNodeAttrs([], $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "code" {
            def codeKids as list of html.Node init [];
            $codeKids[] = html.text($n.text);
            # CommonMark: the language becomes `class="language-<lang>"`, which is
            # what web highlighters key on. No language -> a bare <code>.
            def codeAttrs as list of html.Attr init [];
            if ($n.lang != "") {
                $codeAttrs[] = html.attr("class", "language-" + $n.lang);
            }
            def pre as list of html.Node init [];
            $pre[] = html.element("code", $codeAttrs, $codeKids);
            return html.element("pre", withNodeAttrs([], $n), $pre);
        }
        when "list" { return listNodeToHtml($n, $allowRaw); }
        when "definition_list" {
            def dkids as list of html.Node init [];
            for (def c in $n.children) {
                if ($c.kind == "def_term") {
                    $dkids[] = html.element(
                        "dt",
                        withNodeAttrs([], $c),
                        inlineNodesToHtml($c.children, $allowRaw));
                } else {
                    $dkids[] = html.element(
                        "dd",
                        withNodeAttrs([], $c),
                        mixedToHtml($c.children, $allowRaw));
                }
            }
            return html.element("dl", withNodeAttrs([], $n), $dkids);
        }
        when "table" { return tableNodeToHtml($n, $allowRaw); }
        when "quote" {
            def kids as list of html.Node init [];
            for (def cb in $n.children) {
                $kids[] = nodeToHtml($cb, $allowRaw);
            }
            return html.element("blockquote", withNodeAttrs([], $n), $kids);
        }
        when "line_block" { return lineBlockToHtml($n, $allowRaw); }
        when "footnote", "citation" { return noteToHtml($n, $allowRaw); }
        when "figure" { return figureToHtml($n, $allowRaw); }
        when "topic" {
            def kids as list of html.Node init [];
            if ($n.title != "") {
                def titleAttrs as list of html.Attr init [html.attr("class", "topic-title")];
                def titleText as list of html.Node init [html.text($n.title)];
                $kids[] = html.element("p", $titleAttrs, $titleText);
            }
            for (def c in mixedToHtml($n.children, $allowRaw)) {
                $kids[] = $c;
            }
            def attrs as list of html.Attr init [html.attr("class", "topic")];
            return html.element("aside", withNodeAttrs($attrs, $n), $kids);
        }
        when "rubric" {
            def attrs as list of html.Attr init [html.attr("class", "rubric")];
            return html.element(
                "p",
                withNodeAttrs($attrs, $n),
                inlineNodesToHtml($n.children, $allowRaw));
        }
        when "container" {
            return html.element("div", withNodeAttrs([], $n), mixedToHtml($n.children, $allowRaw));
        }
        when "math" {
            # The TeX source, escaped, between `\[` and `\]` (see math_inline).
            def mathAttrs as list of html.Attr init [html.attr("class", "math")];
            def mathText as list of html.Node init [html.text("\\[" + $n.text + "\\]")];
            return html.element("div", withNodeAttrs($mathAttrs, $n), $mathText);
        }
        when "toc" {
            # Its list was built by resolveGenerated.
            def kids as list of html.Node init [];
            if ($n.title != "") {
                def titleAttrs as list of html.Attr init [html.attr("class", "toc-title")];
                def titleText as list of html.Node init [html.text($n.title)];
                $kids[] = html.element("p", $titleAttrs, $titleText);
            }
            for (def c in $n.children) {
                $kids[] = nodeToHtml($c, $allowRaw);
            }
            def attrs as list of html.Attr init [
                html.attr("class", "toc"),
                html.attr("role", "doc-toc")
            ];
            return html.element("nav", withNodeAttrs($attrs, $n), $kids);
        }
        when "admonition" {
            # The class names are the conventional ones, so a stylesheet written
            # for another generator's callouts already matches. Nothing here
            # ships a stylesheet: the markup carries the kind, and what it looks
            # like is the page's business.
            def kids as list of html.Node init [];
            def labelText as list of html.Node init [html.text(alertLabel($n))];
            def titleAttrs as list of html.Attr init [html.attr("class", "admonition-title")];
            $kids[] = html.element("p", $titleAttrs, $labelText);
            for (def cb in $n.children) {
                $kids[] = nodeToHtml($cb, $allowRaw);
            }
            def attrs as list of html.Attr init [
                html.attr("class", "admonition admonition-" + $n.lang)
            ];
            return html.element("div", withNodeAttrs($attrs, $n), $kids);
        }
        when "thematic_break" {
            def noKids as list of html.Node init [];
            return html.element("hr", withNodeAttrs([], $n), $noKids);
        }
        when "html_block" {
            # SECURITY: raw HTML from the source is escaped by default, so
            # untrusted Markdown (a README, a comment) cannot inject a `<script>`
            # or an event-handler attribute (`<img onerror=...>`). A trusted
            # caller opts back in to verbatim passthrough with
            # `toHtmlWith(md, HtmlOptions{allowRawHtml: true})`.
            if ($allowRaw) {
                return html.raw($n.text);
            }
            return html.text($n.text);
        }
        when "page_break" {
            # A page break has no HTML representation; emit nothing.
            return html.raw("");
        }
        else { return inlineNodeToHtml($n, $allowRaw); }
    }
}

# inlineNodeToAnsi maps one inline Node to terminal-styled text (styling suppresses
# itself when stdout is not a TTY, so piped output is plain).
func inlineNodeToAnsi(n as Node) {
    match ($n.kind) {
        when "text", "html_inline" { return $n.text; }
        when "line_break" { return "\n"; }
        when "codespan" { return ansi.cyan($n.text); }
        when "strong" { return ansi.bold(inlineChildrenToAnsi($n.children)); }
        when "emphasis" { return ansi.italic(inlineChildrenToAnsi($n.children)); }
        when "strikethrough" { return ansi.strike(inlineChildrenToAnsi($n.children)); }
        when "highlight" { return ansi.reverse(inlineChildrenToAnsi($n.children)); }
        when "subscript" { return inlineChildrenToAnsi($n.children); }
        when "superscript" { return inlineChildrenToAnsi($n.children); }
        when "link" {
            return ansi.underline(inlineChildrenToAnsi($n.children)) + " (" + $n.url + ")";
        }
        when "image" { return ansi.dim("[image] ") + $n.text + " (" + $n.url + ")"; }
        when "footnote_ref", "citation_ref" { return ansi.dim(noteLabel($n)); }
        when "cite" { return ansi.italic(inlineChildrenToAnsi($n.children)); }
        when "span", "abbr", "ref" { return inlineChildrenToAnsi($n.children); }
        when "underline" { return ansi.underline(inlineChildrenToAnsi($n.children)); }
        when "math_inline" { return ansi.cyan($n.text); }
        else { return text($n); }
    }
}

func inlineChildrenToAnsi(ns as list of Node) {
    def out as list of string init [];
    for (def c in $ns) {
        $out[] = inlineNodeToAnsi($c);
    }
    return strings.join($out, "");
}

# cellAnsi is a table cell's terminal text. Line breaks and blocks (in a cell of
# a grid table from `rst`) are flattened onto one line: the table draws one line per row.
func cellAnsi(cell as Node) {
    if (not hasBlockChild($cell)) {
        return strings.replace(inlineChildrenToAnsi($cell.children), "\n", " ");
    }
    def parts as list of string init [];
    for (def b in blockify($cell.children)) {
        $parts[] = strings.replace(nodeToAnsi($b), "\n", " ");
    }
    return strings.join($parts, " ");
}

# cellVisWidthNode is the visible terminal width of a cell (styling stripped).
func cellVisWidthNode(cell as Node) {
    return displayWidth(ansi.strip(cellAnsi($cell)));
}

# colWidthsNode is the max visible width of each column over every row; the
# table has as many columns as its widest row, a shorter row is padded.
func colWidthsNode(table as Node) {
    def widths as list of int init [];
    for (def row in $table.children) {
        def c as int init 0;
        for (def cell in $row.children) {
            # Widen column c in place, keeping the accumulator in this frame
            # rather than copying it per cell.
            def w as int init cellVisWidthNode($cell);
            if ($c == len($widths)) {
                $widths[] = $w;
            } elseif ($w > $widths[$c]) {
                $widths[$c] = $w;
            }
            $c = $c + 1;
        }
    }
    return $widths;
}

# ansiRowNode renders one ` | `-separated row padded to the column widths; a
# header row is bold.
func ansiRowNode(row as Node, widths as list of int, bold as bool) {
    def cells as list of string init [];
    def i as int init 0;
    while ($i < len($widths)) {
        def styled as string init "";
        def vis as int init 0;
        def align as string init "none";
        if ($i < len($row.children)) {
            def cell as Node init $row.children[$i];
            $styled = cellAnsi($cell);
            $vis = displayWidth(ansi.strip($styled));
            $align = $cell.align;
        }
        if ($bold) {
            $styled = ansi.bold($styled);
        }
        $cells[] = padCell($styled, $vis, $widths[$i], $align);
        $i = $i + 1;
    }
    return strings.join($cells, " | ");
}

func tableNodeToAnsi(n as Node) {
    # A table always carries its header row from `parse`; a hand-built table with no
    # rows renders as empty rather than indexing past the end.
    if (len($n.children) == 0) {
        return "";
    }
    # The padding a ragged table needs counts against MAX_GRID_BLANKS too.
    gridWidth($n);
    # Spanning cells are laid out on a plain grid first: the terminal draws
    # fixed columns, so a span keeps its text in its first slot. The table is
    # passed on (borrowed), not copied into a local.
    def title as string init numberedText(captionLabel($n, $n.title != ""), $n.title);
    if (hasSpans($n)) {
        return gridToAnsi(gridTable($n), $title);
    }
    return gridToAnsi($n, $title);
}

# gridToAnsi draws a span-free table as text rows under a bold title.
func gridToAnsi(t as Node, title as string) {
    def headRows as int init headerRowCount($t);
    def widths as list of int init colWidthsNode($t);
    def rows as list of string init [];
    if ($title != "") {
        $rows[] = ansi.bold($title);
    }
    def r as int init 0;
    while ($r < len($t.children)) {
        $rows[] = ansiRowNode($t.children[$r], $widths, $r < $headRows);
        # The rule goes under the last header row (none for a headerless table).
        if ($r == $headRows - 1) {
            $rows[] = ansiDivider($widths);
        }
        $r = $r + 1;
    }
    return strings.join($rows, "\n");
}

# inlineItemToAnsi renders the text of a list item that holds inline content
# and nested lists after it only: the inline parts on the marker's line, each nested
# list on the lines under it, one level deeper.
func inlineItemToAnsi(item as Node, depth as int) {
    def parts as list of string init [];
    for (def c in $item.children) {
        if ($c.kind == "list") {
            $parts[] = "\n" + listNodeToAnsi($c, $depth + 1);
        } else {
            $parts[] = inlineNodeToAnsi($c);
        }
    }
    return strings.join($parts, "");
}

# listNodeToAnsi renders a `list` node at nesting `depth` (2 spaces of indent per
# level), recursing into each item's nested sub-list under it. Rendered items
# collect and join once: growing `out` with `+` per item is O(N^2) over a long list.
func listNodeToAnsi(n as Node, depth as int) {
    def out as list of string init [];
    def idx as int init smallIntAttr($n, "start", 1);
    def et as string init listEnumType($n);
    def first as bool init true;
    def pad as string init strings.replicate("  ", $depth + 1);
    for (def item in $n.children) {
        if (not $first) {
            $out[] = "\n";
        }
        $first = false;
        def marker as string init "- ";
        if ($n.ordered) {
            $marker = enumMarker($et, $idx) + ". ";
        }
        # GFM task list item: show the checkbox after the bullet ("- [x] done").
        if (attr($item, "task") == "true") {
            if (attr($item, "checked") == "true") {
                $marker = $marker + "[x] ";
            } else {
                $marker = $marker + "[ ] ";
            }
        }
        if (needsBlockLayout($item)) {
            $out[] = blockItemToAnsi($item, $pad, $marker, $depth);
        } else {
            $out[] = $pad + $marker + inlineItemToAnsi($item, $depth);
        }
        $idx = $idx + 1;
    }
    return strings.join($out, "");
}

# needsBlockLayout reports whether an item holds a block other than a nested
# list (a loose item's paragraphs, a code block, a quote) or inline content
# after a nested list, which take the block layout below instead of the inline
# one.
func needsBlockLayout(n as Node) {
    def nested as bool init false;
    for (def c in $n.children) {
        if ($c.kind == "list") {
            $nested = true;
        } elseif (isBlockKind($c.kind) or
            ($nested and ($c.kind != "text" or strings.trim($c.text) != ""))) {
            return true;
        }
    }
    return false;
}

# blockItemToAnsi lays out a list item that holds blocks: the first block on the
# marker's line, every later line indented to the item's text column, and a
# nested list at its own depth.
func blockItemToAnsi(item as Node, pad as string, marker as string, depth as int) {
    def col as string init strings.replicate(" ", len($pad) + len($marker));
    def parts as list of string init [];
    for (def b in blockify($item.children)) {
        if ($b.kind == "list") {
            $parts[] = listNodeToAnsi($b, $depth + 1);
        } else {
            $parts[] = indentLines(nodeToAnsi($b), $col);
        }
    }
    def body as string init strings.join($parts, "\n");
    # The first line takes the marker in place of the indent. A nested list
    # that opens the item starts on the line below the marker.
    if (strings.startsWith($body, $col)) {
        return $pad + $marker + $body[len($col)..];
    }
    return $pad + strings.trimRight($marker) + "\n" + $body;
}

# blocksToAnsi renders mixed content as blocks one per line, for the containers
# that hold them (a description, a footnote, a topic).
func blocksToAnsi(ns as list of Node) {
    def parts as list of string init [];
    for (def b in blockify($ns)) {
        $parts[] = nodeToAnsi($b);
    }
    return strings.join($parts, "\n");
}

# lineBlockToAnsi renders a line block, a nested one indented four columns.
func lineBlockToAnsi(n as Node) {
    def lines as list of string init [];
    for (def c in $n.children) {
        if ($c.kind == "line_block") {
            $lines[] = indentLines(lineBlockToAnsi($c), "    ");
        } else {
            $lines[] = inlineChildrenToAnsi($c.children);
        }
    }
    return strings.join($lines, "\n");
}

# figurePartToAnsi renders one child of a `figure`: the caption in italics, the
# legend's blocks, and the image or any other child as the block or inline node
# it is.
func figurePartToAnsi(c as Node) {
    match ($c.kind) {
        when "caption" { return ansi.italic(inlineChildrenToAnsi($c.children)); }
        when "legend" { return blocksToAnsi($c.children); }
    }
    if (isBlockKind($c.kind)) {
        return nodeToAnsi($c);
    }
    return inlineNodeToAnsi($c);
}

# tocLinesAnsi adds the entries of a contents list to `lines`, each on its own
# line, indented two columns per level under `pad`.
func tocLinesAnsi(lines as list of string, entries as Node, pad as string) as list of string {
    for (def item in $entries.children) {
        # An entry's inline nodes (a number, its title) share its line.
        def label as list of Node init [];
        for (def c in $item.children) {
            if ($c.kind != "list") {
                $label[] = $c;
            }
        }
        if (len($label) > 0) {
            $lines[] = $pad + inlineChildrenToAnsi($label);
        }
        for (def c in $item.children) {
            if ($c.kind == "list") {
                $lines = tocLinesAnsi($lines, $c, $pad + "  ");
            }
        }
    }
    return $lines;
}

# nodeToAnsi renders one block Node to terminal text.
func nodeToAnsi(n as Node) {
    match ($n.kind) {
        when "table" { return tableNodeToAnsi($n); }
        when "heading" {
            return ansi.bold(inlineChildrenToAnsi(numberedInline(numberOf($n), $n.children)));
        }
        when "code", "math" { return ansi.dim(indentLines($n.text, "    ")); }
        when "toc" {
            # Its list was built by resolveGenerated, of plain text.
            def lines as list of string init [];
            if ($n.title != "") {
                $lines[] = ansi.bold($n.title);
            }
            for (def c in $n.children) {
                $lines = tocLinesAnsi($lines, $c, "");
            }
            return strings.join($lines, "\n");
        }
        when "list" { return listNodeToAnsi($n, 0); }
        when "definition_list" {
            def parts as list of string init [];
            for (def c in $n.children) {
                if ($c.kind == "def_term") {
                    $parts[] = ansi.bold(inlineChildrenToAnsi($c.children));
                } elseif (hasBlockChild($c)) {
                    $parts[] = indentLines(blocksToAnsi($c.children), "    ");
                } else {
                    $parts[] = "    " + inlineChildrenToAnsi($c.children);
                }
            }
            return strings.join($parts, "\n");
        }
        when "quote" {
            def parts as list of string init [];
            for (def cb in $n.children) {
                $parts[] = nodeToAnsi($cb);
            }
            return indentLines(strings.join($parts, "\n"), ansi.dim("> "));
        }
        when "admonition" {
            # A terminal has no panel to draw, so the label carries the weight:
            # bold, above the quotation it opened.
            def parts as list of string init [ansi.bold(alertLabel($n))];
            for (def cb in $n.children) {
                $parts[] = nodeToAnsi($cb);
            }
            return indentLines(strings.join($parts, "\n"), ansi.dim("> "));
        }
        when "paragraph" { return inlineChildrenToAnsi($n.children); }
        when "thematic_break" { return ansi.dim(strings.replicate("-", 40)); }
        when "html_block" {
            # Raw HTML has no terminal representation; drop it.
            return "";
        }
        when "page_break" { return ""; }
        when "line_block" { return lineBlockToAnsi($n); }
        when "footnote", "citation" {
            # The label hangs in front of the note, its text indented past it.
            def label as string init noteLabel($n) + " ";
            def body as string init indentLines(
                blocksToAnsi($n.children),
                strings.replicate(" ", len($label)));
            return ansi.dim($label) + $body[len($label)..];
        }
        when "figure" {
            # The number's label opens the first caption, or is a line of its
            # own after the figure.
            def parts as list of string init [];
            def label as string init captionLabel($n, hasCaption($n));
            for (def c in $n.children) {
                if ($c.kind == "caption" and $label != "") {
                    $c.children = numberedInline($label, $c.children);
                    $label = "";
                }
                $parts[] = figurePartToAnsi($c);
            }
            if ($label != "") {
                $parts[] = ansi.italic($label);
            }
            return strings.join($parts, "\n");
        }
        when "topic" {
            def body as string init blocksToAnsi($n.children);
            if ($n.title == "") {
                return $body;
            }
            return ansi.bold($n.title) + "\n" + $body;
        }
        when "rubric" { return ansi.bold(inlineChildrenToAnsi($n.children)); }
        when "container" {
            def parts as list of string init [];
            for (def b in blockify($n.children)) {
                $parts[] = nodeToAnsi($b);
            }
            return strings.join($parts, "\n\n");
        }
        else { return inlineChildrenToAnsi($n.children); }
    }
}

# TERMINAL_UNSAFE matches the characters a terminal acts on instead of printing:
# C0 controls other than tab and newline, DEL, and C1 (U+0080-U+009F, which
# includes the 8-bit CSI / OSC introducers).
def const TERMINAL_UNSAFE as string init '[\x00-\x08\x0b-\x1f\x7f-\x{9f}]';

# terminalSafe returns n with every string field of it and its descendants
# cleaned of TERMINAL_UNSAFE characters (each becomes U+FFFD), so source text
# can't emit its own escape sequences through the ANSI renderer.
func terminalSafe(n as Node) {
    $n.text = terminalText($n.text);
    $n.url = terminalText($n.url);
    $n.title = terminalText($n.title);
    $n.lang = terminalText($n.lang);
    for (def k in maps.keys($n.attrs)) {
        $n.attrs[$k] = terminalText($n.attrs[$k]);
    }
    for (def i in 0..len($n.children)) {
        $n.children[$i] = terminalSafe($n.children[$i]);
    }
    return $n;
}

# hasTerminalUnsafe reports whether any string field of n or its descendants
# holds a TERMINAL_UNSAFE character: a read-only walk, so a clean tree is not
# copied.
func hasTerminalUnsafe(n as Node) {
    if (regex.matches(TERMINAL_UNSAFE, $n.text + $n.url + $n.title + $n.lang)) {
        return true;
    }
    if (len($n.attrs) > 0) {
        if (regex.matches(TERMINAL_UNSAFE, strings.join(maps.values($n.attrs), ""))) {
            return true;
        }
    }
    for (def i in 0..len($n.children)) {
        if (hasTerminalUnsafe($n.children[$i])) {
            return true;
        }
    }
    return false;
}

# terminalText replaces each TERMINAL_UNSAFE character of s with U+FFFD.
func terminalText(s as string) {
    if ($s == "") {
        return $s;
    }
    return regex.replace(TERMINAL_UNSAFE, $s, "\uFFFD");
}

# htmlBlocksToString renders a block list to an HTML string. `allowRaw` controls
# whether a raw `html_block` is emitted verbatim (trusted) or escaped (the safe
# default) - see nodeToHtml's html_block arm.
func htmlBlocksToString(blocks as list of Node, allowRaw as bool, xhtml as bool) {
    if (blocksHaveGenerated($blocks)) {
        return htmlNodesToString(resolveGenerated($blocks, true), $allowRaw, $xhtml);
    }
    return htmlNodesToString($blocks, $allowRaw, $xhtml);
}

# htmlNodesToString is htmlBlocksToString for blocks whose `toc` and `ref`
# nodes are resolved.
func htmlNodesToString(blocks as list of Node, allowRaw as bool, xhtml as bool) {
    def nodes as list of html.Node init [];
    for (def c in $blocks) {
        $nodes[] = nodeToHtml($c, $allowRaw);
    }
    if ($xhtml) {
        return xmlSafe(html.renderAllXhtml(xhtmlAligned($nodes)));
    }
    return html.renderAll($nodes);
}

# XML_UNSAFE matches the characters XML 1.0 does not allow in a document, not
# even as a character reference: C0 controls other than tab, newline and
# carriage return, and U+FFFE / U+FFFF.
def const XML_UNSAFE as string init '[\x00-\x08\x0b\x0c\x0e-\x1f\x{fffe}\x{ffff}]';

# xmlSafe replaces each XML_UNSAFE character of rendered XHTML with U+FFFD. The
# markup itself never holds one, so this reaches exactly the text, attribute
# values and raw HTML the tree carried, and the output stays well-formed.
func xmlSafe(s as string) {
    if (not regex.matches(XML_UNSAFE, $s)) {
        return $s;
    }
    return regex.replace(XML_UNSAFE, $s, "\uFFFD");
}

# xhtmlAligned turns a table cell's `align` attribute into
# `style="text-align: ..."`. HTML5, and so an EPUB 3 content document, has no
# `align` on `th` / `td` (EPUBCheck: RSC-005); HTML keeps `align`, which a
# Content-Security-Policy without inline styles still honours.
func xhtmlAligned(nodes as list of html.Node) {
    def out as list of html.Node init [];
    for (def n in $nodes) {
        if (len($n.children) == 0 and len($n.attrs) == 0) {
            $out[] = $n;
            continue;
        }
        def node as html.Node init $n;
        if ($n.tag == "th" or $n.tag == "td") {
            $node.attrs = cellStyle($n.attrs);
        }
        if (len($n.children) > 0) {
            $node.children = xhtmlAligned($n.children);
        }
        $out[] = $node;
    }
    return $out;
}

# cellStyle moves `align` into `style`, ahead of any style the cell already has.
# Only an ATTR_ALIGNS value becomes a rule; any other `align` is dropped, so no
# value reaches the CSS that is not a keyword.
func cellStyle(attrs as list of html.Attr) {
    def align as string init "";
    def found as bool init false;
    for (def a in $attrs) {
        if ($a.name == "align") {
            $align = $a.value;
            $found = true;
        }
    }
    if (not $found) {
        return $attrs;
    }
    if (not maps.has(ATTR_ALIGNS, $align)) {
        def kept as list of html.Attr init [];
        for (def a in $attrs) {
            if ($a.name != "align") {
                $kept[] = $a;
            }
        }
        return $kept;
    }
    def rule as string init "text-align: " + $align + ";";
    def out as list of html.Attr init [];
    def styled as bool init false;
    for (def a in $attrs) {
        if ($a.name == "align") {
            continue;
        }
        if ($a.name == "style") {
            $out[] = html.attr("style", $rule + " " + $a.value);
            $styled = true;
        } else {
            $out[] = $a;
        }
    }
    if (not $styled) {
        $out[] = html.attr("style", $rule);
    }
    return $out;
}

# checkRender walks a tree before a renderer does: a tree deeper than
# MAX_JSON_DEPTH nodes or of more than MAX_JSON_NODES is kind "limit" (the caps
# of the JSON form), and a heading whose level is not 1-6 is kind "doctree"
# (HTML has <h1> to <h6>, PDF six heading sizes), and so are a `toc` whose
# `depth` is not a heading level and a `ref` whose `url` is not `#` and an id,
# as the JSON form refuses them. It returns the node count.
func checkRender(n as Node, depth as int, budget as int) as int {
    checkCaps($depth, $budget);
    if ($n.kind == "heading" and ($n.level < 1 or $n.level > 6)) {
        treeFail("doctree: a heading's level must be 1-6, got {$n.level}");
    }
    if ($n.kind == "toc" and maps.has($n.attrs, "depth") and
        not regex.matches(KNOWN_ATTRS["toc depth"], $n.attrs["depth"])) {
        treeFail("doctree: a toc's depth must be " + KNOWN_ATTR_RULE["toc depth"] + ", got \"" +
            $n.attrs["depth"] + "\"");
    }
    if ($n.kind == "ref" and not refTarget($n.url)) {
        treeFail("doctree: " + refRule($n.url));
    }
    def used as int init 1;
    for (def c in $n.children) {
        $used = $used + checkRender($c, $depth + 1, $budget - $used);
    }
    return $used;
}

/**
 * Render a document tree (a `parse` result, or a hand-built one) to a string.
 * `format` is `"html"` (block elements concatenated, no indentation), `"xhtml"`
 * (the same, but well-formed XML for an EPUB / XHTML content document: void
 * elements self-close, boolean attributes expand, and a character XML 1.0
 * does not allow becomes U+FFFD), or `"ansi"` (styled terminal text, blocks
 * separated by a blank line; control characters in the source text other than
 * tab and newline become U+FFFD). A `"document"` node renders its children;
 * any other node renders as a single block.
 * @param format {string} "html", "xhtml", or "ansi"
 * @param doc {Node} the document (or block) node to render
 * @return {string} the rendered document
 * @throws {Error} kind "doctree": an unknown format, a heading whose level is
 *   not 1-6, a `toc` whose `depth` is not 1-6, a `ref` whose `url` is not `#`
 *   and an id
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000; `toc` nodes listing more than 50,000 headings together, or these
 *   and `ref` nodes repeating more than 16,777,216 characters; an ANSI
 *   table whose grid needs more than 50,000 empty cells
 */
export func render(format as string, doc as Node) as string {
    if ($format != "html" and $format != "xhtml" and $format != "ansi") {
        treeFail("unknown render format \"" + $format +
            "\" (want \"html\", \"xhtml\", or \"ansi\")");
    }
    checkRender($doc, 1, MAX_JSON_NODES);
    if ($doc.kind == "document") {
        return renderBlocks($doc.children, $format);
    }
    if ($format == "ansi") {
        return renderBlocks([rootBlock($doc)], $format);
    }
    return renderBlocks([$doc], $format);
}

# rootBlock is a root other than a document as the block a renderer lays out: an
# inline node becomes a paragraph.
func rootBlock(n as Node) as Node {
    if (KIND_CLASS[$n.kind] != "inline") {
        return $n;
    }
    def p as Node init nodeOf("paragraph");
    $p.children[] = $n;
    return $p;
}

# renderBlocks renders top-level blocks to a format. A separate function so a
# document's children are passed (borrowed), not copied into a local.
func renderBlocks(blocks as list of Node, format as string) {
    if ($format == "html") {
        return htmlBlocksToString($blocks, false, false);
    }
    if ($format == "xhtml") {
        return htmlBlocksToString($blocks, false, true);
    }
    if ($format == "ansi") {
        if (blocksHaveGenerated($blocks)) {
            return ansiBlocksToString(resolveGenerated($blocks, false));
        }
        return ansiBlocksToString($blocks);
    }
    treeFail("unknown render format \"" + $format + "\" (want \"html\", \"xhtml\", or \"ansi\")");
}

# ansiBlocksToString renders top-level blocks, their `toc` and `ref` nodes
# resolved, to terminal text separated by blank lines.
func ansiBlocksToString(blocks as list of Node) {
    def parts as list of string init [];
    def first as bool init true;
    for (def c in $blocks) {
        if (not $first) {
            $parts[] = "\n\n";
        }
        $first = false;
        if (hasTerminalUnsafe($c)) {
            $parts[] = nodeToAnsi(terminalSafe($c));
        } else {
            $parts[] = nodeToAnsi($c);
        }
    }
    return strings.join($parts, "");
}

/**
 * Options for `renderHtml`.
 * @field allowRawHtml {bool} pass `html_block` nodes through verbatim (trusted
 *   input only). Default (zero value) is false: raw HTML is escaped.
 * @field xhtml {bool} write well-formed XHTML (void elements self-close, boolean
 *   attributes expand) instead of HTML
 * @field onLoss {string} what to do with what HTML cannot write (`HTML_CAPS`):
 *   "drop" (the default) leaves it out, "refuse" throws before writing
 * @field standalone {bool} write a complete page instead of a fragment: the
 *   doctype, `<html lang>`, a `<head>` with `<meta charset>`, `<title>` and
 *   `<meta>` elements from the document's `meta`, and the content in `<body>`
 */
export def struct HtmlOptions {
    allowRawHtml as bool,
    xhtml as bool,
    onLoss as string init "drop",
    standalone as bool
};

# The XHTML namespace a standalone XHTML page declares.
def const XHTML_NS as string init "http://www.w3.org/1999/xhtml";

# metaElement is a `<meta name content>` element of a standalone page's head.
func metaElement(name as string, content as string) as html.Node {
    def none as list of html.Node init [];
    return html.element("meta", [html.attr("name", $name), html.attr("content", $content)], $none);
}

# pageHead is the `<head>` of a standalone page for metadata `m`: the charset,
# the title (empty when `m` has none), an `author` per author, the subtitle as
# `description`, `dcterms.date` and `keywords` (joined with ", ").
func pageHead(m as Meta) as html.Node {
    def none as list of html.Node init [];
    def kids as list of html.Node init [
        html.element("meta", [html.attr("charset", "utf-8")], $none),
        html.element("title", [], [html.text($m.title)])
    ];
    for (def a in $m.authors) {
        $kids[] = metaElement("author", $a);
    }
    if ($m.subtitle != "") {
        $kids[] = metaElement("description", $m.subtitle);
    }
    if ($m.date != "") {
        $kids[] = metaElement("dcterms.date", $m.date);
    }
    if (len($m.keywords) > 0) {
        $kids[] = metaElement("keywords", strings.join($m.keywords, ", "));
    }
    return html.element("head", [], $kids);
}

# htmlPage wraps a rendered fragment `body` in a standalone page for metadata
# `m`: HTML, or XHTML with its namespace and `xml:lang`.
func htmlPage(m as Meta, body as string, xhtml as bool) as string {
    def attrs as list of html.Attr init [];
    if ($xhtml) {
        $attrs[] = html.attr("xmlns", XHTML_NS);
    }
    if ($m.lang != "") {
        $attrs[] = html.attr("lang", $m.lang);
        if ($xhtml) {
            $attrs[] = html.Attr{name: "xml:lang", value: $m.lang, boolean: false};
        }
    }
    # The open and close tags of an empty <html>, the page put between them.
    def none as list of html.Node init [];
    def frame as string init html.render(html.element("html", $attrs, $none));
    def head as string init html.render(pageHead($m));
    def prolog as string init "<!DOCTYPE html>\n";
    if ($xhtml) {
        $frame = xmlSafe(html.renderXhtml(html.element("html", $attrs, $none)));
        $head = xmlSafe(html.renderXhtml(pageHead($m)));
        $prolog = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" + $prolog;
    }
    def close as int init len($frame) - len("</html>");
    return $prolog + $frame[..$close] + "\n" + $head + "\n<body>\n" + $body + "\n</body>\n" +
        $frame[$close..] + "\n";
}

# htmlCapsFor is HTML_CAPS for a render: a fragment has no head, so it writes
# none of a document's `meta`.
func htmlCapsFor(standalone as bool) as Caps {
    if ($standalone) {
        return HTML_CAPS;
    }
    def caps as Caps init HTML_CAPS;
    $caps.kinds["document"].fields = [];
    return $caps;
}

/**
 * Render a document (or a single block) to HTML with explicit options. `render`
 * with `"html"` / `"xhtml"` is this with the default options. With
 * `standalone` the result is a complete page whose head carries the
 * document's `meta`, escaped: `<html lang>`, `<meta charset>`, `<title>`, an
 * `author` per author, the subtitle as `description`, `dcterms.date` and
 * `keywords`.
 * @param doc {Node} the document (or block) node to render
 * @param opts? {HtmlOptions} the render options (`HtmlOptions{}` when left out)
 * @return {string} the rendered HTML
 * @throws {Error} kind "doctree": a heading whose level is not 1-6, a `toc` or
 *   `ref` as `render` refuses it, an `onLoss` other than "drop" or "refuse",
 *   a loss under "refuse" (the first, by its JSON Pointer)
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 */
export func renderHtml(doc as Node, opts? as HtmlOptions) as string {
    checkRender($doc, 1, MAX_JSON_NODES);
    applyOnLoss("renderHtml", $opts.onLoss, $doc, htmlCapsFor($opts.standalone));
    # The children are passed as they are: a local list would copy the tree.
    def body as string init "";
    if ($doc.kind == "document") {
        $body = htmlBlocksToString($doc.children, $opts.allowRawHtml, $opts.xhtml);
    } else {
        $body = htmlBlocksToString([$doc], $opts.allowRawHtml, $opts.xhtml);
    }
    if (not $opts.standalone) {
        return $body;
    }
    return htmlPage($doc.meta, $body, $opts.xhtml);
}

# --- PDF rendering, through pdf (exported) -----------------------

# --- options -------------------------------------------------------

/**
 * A fill colour (0-255 RGB) that may be off. `on: false` means "no fill" (draw
 * nothing); an `on: true` fill paints a background behind a heading or a table
 * header row. Build one with `gray` / `rgb`, or `noFill` for none.
 * @field on {bool} whether the fill is applied at all
 * @field r {int} red 0-255
 * @field g {int} green 0-255
 * @field b {int} blue 0-255
 */
export def struct Fill {
    on as bool,
    r as int,
    g as int,
    b as int
};

/**
 * The style for a heading level - currently just a `background` fill painted behind
 * the heading text (a shaded bar). A struct so more style knobs can be added later.
 * @field background {Fill} the background fill (off for none)
 */
export def struct HeadingStyle {
    background as Fill
};

/**
 * No fill (a transparent background).
 * @return {Fill} an off fill
 */
export func noFill() as Fill {
    return Fill{on: false, r: 0, g: 0, b: 0};
}

/**
 * A grey fill of the given 0-255 level (0 black, 255 white).
 * @param level {int} the grey level, 0-255
 * @return {Fill} the fill
 */
export func gray(level as int) as Fill {
    return Fill{on: true, r: $level, g: $level, b: $level};
}

/**
 * An RGB fill (each component 0-255).
 * @param r {int} red 0-255
 * @param g {int} green 0-255
 * @param b {int} blue 0-255
 * @return {Fill} the fill
 */
export func rgb(r as int, g as int, b as int) as Fill {
    return Fill{on: true, r: $r, g: $g, b: $b};
}

/**
 * A heading style with the given background fill.
 * @param background {Fill} the background fill (off for none)
 * @return {HeadingStyle} the style
 */
export func headingStyle(background as Fill) as HeadingStyle {
    return HeadingStyle{background: $background};
}

/**
 * Page geometry and fonts for a render. `margin` is applied to all four sides;
 * `bodyFont` / `boldFont` / `italicFont` / `monoFont` are standard-14 font names for
 * body text and its inline styles, `headingFont` for headings. `bodySize` is the
 * body point size; heading sizes derive from the heading level.
 *
 * Each of the five font roles may instead draw in an embedded TrueType face
 * (`bodyFace` ... `headingFace`, from `pdf.loadFont`), with a list of fallback
 * faces for the characters the first one lacks (`bodyFallbacks` ...). A role
 * with a face draws and measures in it; a role with only fallbacks keeps its
 * standard-14 font for what WinAnsi covers and draws the rest in the fallbacks;
 * a role with neither draws exactly as before. A character no font of its role
 * has is drawn as `unencodable` and listed by `layoutPdf`.
 * @field pageWidth {int} page width in points (Letter 612, A4 595)
 * @field pageHeight {int} page height in points (Letter 792, A4 842)
 * @field margin {int} margin on every side, in points
 * @field bodyFont {string} standard-14 font for body text
 * @field boldFont {string} standard-14 font for `**strong**`
 * @field italicFont {string} standard-14 font for `*emphasis*`
 * @field monoFont {string} standard-14 font for inline / block code
 * @field headingFont {string} standard-14 font for headings
 * @field bodySize {int} body text point size
 * @field tablePad {int} padding inside a table cell, in points (table density)
 * @field tableHeaderFill {Fill} background fill behind a table's header row (off for none)
 * @field headingStyles {list of HeadingStyle} per-level heading style; index 0 is h1,
 *   1 is h2, and so on (missing / off entries render with no background)
 * @field title {string} PDF document Title metadata ("" = unset)
 * @field author {string} PDF document Author metadata ("" = unset)
 * @field subject {string} PDF document Subject metadata ("" = unset)
 * @field keywords {string} PDF document Keywords metadata ("" = unset)
 * @field bookmarkLevel {int} bookmark headings up to this level (0 = none; 2 = h1 + h2)
 * @field unencodable {string} substitute for a character no font of its role can
 *   draw: outside WinAnsi for a standard-14 font, missing from every embedded
 *   face ("?" default; "" drops it); `layoutPdf` lists each one
 * @field codeFill {Fill} background fill behind a code block no taller than a
 *   page (off for none)
 * @field codeBorder {Fill} border stroke around a code block (off for none)
 * @field quoteFill {Fill} background fill behind a blockquote (off for none)
 * @field quoteRule {Fill} colour of the vertical bar down a blockquote's left edge (off for none)
 * @field creator {string} PDF document Creator metadata ("" = unset)
 * @field producer {string} PDF document Producer metadata ("" = keep the pdf default)
 * @field admonitionLabels {map of string to string} what to call each admonition
 *   kind - `{"note": "Hinweis", ...}` - for a book laid out in a language other
 *   than English. A kind that is missing is called by its own name; a marker
 *   that carried a title is called by that, since the title is the author's own
 *   words rather than the renderer's.
 * @field images {map of string to pdf.Image} pictures to draw, keyed by the image URL
 *   exactly as written in the source (empty = every `![alt](url)` stays `[alt]` text);
 *   load each with `pdf.loadImage`, each with a unique resource name
 * @field imageDpi {int} pixels-to-points scale for a drawn image (default 96; 0 or a
 *   negative throws kind "doctree")
 * @field bodyFace {pdf.LoadedFont} embedded face for body text (no name = use `bodyFont`)
 * @field boldFace {pdf.LoadedFont} embedded face for `**strong**` (no name = use `boldFont`)
 * @field italicFace {pdf.LoadedFont} embedded face for `*emphasis*` (no name = use `italicFont`)
 * @field monoFace {pdf.LoadedFont} embedded face for code (no name = use `monoFont`)
 * @field headingFace {pdf.LoadedFont} embedded face for headings (no name = use `headingFont`)
 * @field bodyFallbacks {list of pdf.LoadedFont} faces tried in order for a body
 *   character the body font lacks
 * @field boldFallbacks {list of pdf.LoadedFont} the same for bold text
 * @field italicFallbacks {list of pdf.LoadedFont} the same for italic text
 * @field monoFallbacks {list of pdf.LoadedFont} the same for code
 * @field headingFallbacks {list of pdf.LoadedFont} the same for headings
 * @field onLoss {string} what to do with what the PDF layout cannot write
 *   (`PDF_CAPS`): "drop" (the default) leaves it out, "refuse" throws
 *   before laying anything out
 * @field tagged {bool} write tagged PDF claiming PDF/UA-1: a structure tree
 *   of the document, alt text, the language (default false)
 * @field pdfa {string} claim PDF/A: "2b", or "" (the default) for none
 */
export def struct PdfOptions {
    pageWidth as int init 612,
    pageHeight as int init 792,
    margin as int init 54,
    bodyFont as string init "Helvetica",
    boldFont as string init "Helvetica-Bold",
    italicFont as string init "Helvetica-Oblique",
    monoFont as string init "Courier",
    headingFont as string init "Helvetica-Bold",
    bodySize as int init 11,
    tablePad as int init 4,
    tableHeaderFill as Fill,
    headingStyles as list of HeadingStyle,
    title as string,
    author as string,
    subject as string,
    keywords as string,
    bookmarkLevel as int,
    unencodable as string init "?",
    codeFill as Fill,
    codeBorder as Fill,
    quoteFill as Fill,
    quoteRule as Fill,
    creator as string,
    producer as string,
    admonitionLabels as map of string to string,
    images as map of string to pdf.Image,
    imageDpi as int init 96,
    bodyFace as pdf.LoadedFont,
    boldFace as pdf.LoadedFont,
    italicFace as pdf.LoadedFont,
    monoFace as pdf.LoadedFont,
    headingFace as pdf.LoadedFont,
    bodyFallbacks as list of pdf.LoadedFont,
    boldFallbacks as list of pdf.LoadedFont,
    italicFallbacks as list of pdf.LoadedFont,
    monoFallbacks as list of pdf.LoadedFont,
    headingFallbacks as list of pdf.LoadedFont,
    onLoss as string init "drop",
    tagged as bool,
    pdfa as string
};

/**
 * The default options: US Letter, 54-point margins, the Helvetica family for body /
 * bold / italic / headings, Courier for code, 11-point body. They are the field
 * defaults, so `PdfOptions{}` and a literal naming only the fields that differ
 * start from them too. Copy and tweak fields (value semantics) to customise.
 *
 * `images` is empty by default, so `![alt](url)` renders as its `[alt]` text.
 * To draw pictures, load each with `pdf.loadImage(name, bytes)` and put
 * it in `images` keyed by the image URL exactly as it appears in the Markdown
 * source (`markdown` never touches the filesystem - the caller supplies the
 * bytes); each image `name` must be unique. `imageDpi` (default 96) converts a
 * picture's pixel size to points; a picture wider than the text column shrinks to
 * it, keeping aspect ratio. Only a paragraph that is a single image is drawn; an
 * image inline in a sentence keeps its `[alt]` text.
 *
 * No role has an embedded face: set `bodyFace` and the others (and their
 * fallback lists) to draw text the standard-14 fonts cannot.
 * @return {PdfOptions} the default options
 */
export func pdfDefaults() as PdfOptions {
    def noFace as pdf.LoadedFont;
    def noFaces as list of pdf.LoadedFont init [];
    return PdfOptions{
        pageWidth: 612,
        pageHeight: 792,
        margin: 54,
        bodyFont: "Helvetica",
        boldFont: "Helvetica-Bold",
        italicFont: "Helvetica-Oblique",
        monoFont: "Courier",
        headingFont: "Helvetica-Bold",
        bodySize: 11,
        tablePad: 4,
        tableHeaderFill: noFill(),
        headingStyles: [],
        title: "",
        author: "",
        subject: "",
        keywords: "",
        bookmarkLevel: 0,
        unencodable: "?",
        codeFill: noFill(),
        codeBorder: noFill(),
        quoteFill: noFill(),
        quoteRule: noFill(),
        creator: "",
        producer: "",
        admonitionLabels: {},
        images: {},
        imageDpi: 96,
        bodyFace: $noFace,
        boldFace: $noFace,
        italicFace: $noFace,
        monoFace: $noFace,
        headingFace: $noFace,
        bodyFallbacks: $noFaces,
        boldFallbacks: $noFaces,
        italicFallbacks: $noFaces,
        monoFallbacks: $noFaces,
        headingFallbacks: $noFaces,
        onLoss: "drop",
        tagged: false,
        pdfa: ""
    };
}

/**
 * One character a PDF render could not draw: no font of its role has a glyph for
 * it (for a role without an embedded face: WinAnsi cannot encode it), so the page
 * shows the `unencodable` substitute in its place. `layoutPdf` lists every such
 * character in the order the layout met it.
 * @field char {string} the character
 * @field codepoint {int} its Unicode code point
 * @field role {string} the font role it was set in: "body", "bold", "italic",
 *   "mono" or "heading"
 * @field pageNr {int} the 1-based number of the page it falls on
 * @field y {int} the baseline of its line (a table row's first line), in PDF
 *   points from the bottom of the page
 * @field context {string} the word, line, heading or table cell it appears in, as
 *   written in the source
 */
export def struct MissingGlyph {
    char as string,
    codepoint as int,
    role as string,
    pageNr as int,
    y as int,
    context as string
};

/**
 * What `layoutPdf` returns: the laid-out document, the characters it could
 * not draw and the internal links that lead nowhere.
 * @field doc {pdf.Document} the laid-out document, not yet serialised
 * @field missing {list of MissingGlyph} every character drawn as the
 *   `unencodable` substitute, in layout order (empty when nothing was lost)
 * @field unresolved {list of LinkIssue} every `#id` link, `ref`, note
 *   reference or note back link whose id is on no node the layout placed,
 *   as `checkLinks` reports it (`what` `"missing"`), in document order; its
 *   text is laid out as plain text
 */
export def struct PdfResult {
    doc as pdf.Document,
    missing as list of MissingGlyph,
    unresolved as list of LinkIssue
};

# --- fonts: standard-14 names and embedded faces -------------------

# What the layout keeps of an embedded face: its resource name (for the content
# stream) and its units per em (to scale its advances). The face's bytes stay out
# of the Layout, which block renderers copy.
def struct FaceMetrics {
    name as string,
    upem as int
};

# One font role (body, bold, italic, mono, heading). `std` is its standard-14
# font. A role is `chained` when it has an embedded face or fallback faces: it
# then draws through `pick`, which maps each code point the document holds to
# the font that draws it, packed as slot * PICK_SLOT + code point * PICK_CP +
# glyph id * 65536 + advance (slot 0 is `std`, slot k the kit's face k - 1), or
# -1 when no font of the chain has it. It is keyed by the character itself, so a
# word is looked up without converting each character to its code point.
# `subst` is the part of the `unencodable` substitute the chain can draw.
def struct RoleFont {
    std as string,
    chained as bool,
    pick as map of string to int,
    subst as string
};

# The fonts of one render: the five roles, the embedded faces they draw in, and
# the substitute for a character none of a role's fonts has.
def struct FontKit {
    unenc as string,
    faces as list of FaceMetrics,
    body as RoleFont,
    bold as RoleFont,
    italic as RoleFont,
    mono as RoleFont,
    heading as RoleFont
};

# One run of a string that a single font of a chained role draws.
def struct KRun {
    slot as int,
    text as string,
    gids as list of int,
    cps as list of int,
    units as int
};

# The glyph ids and advances of every collected code point in one face, in the
# order of the code-point list.
def struct FaceGlyphs {
    gids as list of int,
    advs as list of int
};

def const PICK_SLOT as int init 9007199254740992;
def const PICK_CP as int init 4294967296;

# plainRole is a role drawn in its standard-14 font alone.
func plainRole(std as string) {
    def none as map of string to int init {};
    return RoleFont{std: $std, chained: false, pick: $none, subst: ""};
}

# plainKit is the font kit of a render without embedded faces: every role draws
# in its standard-14 font, exactly as before faces existed.
func plainKit(opts as PdfOptions) {
    def noFaces as list of FaceMetrics init [];
    return FontKit{
        unenc: $opts.unencodable,
        faces: $noFaces,
        body: plainRole($opts.bodyFont),
        bold: plainRole($opts.boldFont),
        italic: plainRole($opts.italicFont),
        mono: plainRole($opts.monoFont),
        heading: plainRole($opts.headingFont)
    };
}

# fontKey is the font a run of a role is set in, as IWord and the layout carry
# it: the standard-14 name for a plain role, "@" + the role for a chained one.
func fontKey(kit as FontKit, role as string) {
    match ($role) {
        when "bold" { return roleKey($kit.bold.chained, $kit.bold.std, "bold"); }
        when "italic" { return roleKey($kit.italic.chained, $kit.italic.std, "italic"); }
        when "mono" { return roleKey($kit.mono.chained, $kit.mono.std, "mono"); }
        when "heading" { return roleKey($kit.heading.chained, $kit.heading.std, "heading"); }
        else { return roleKey($kit.body.chained, $kit.body.std, "body"); }
    }
}

func roleKey(chained as bool, std as string, role as string) {
    if ($chained) {
        return "@" + $role;
    }
    return $std;
}

# isChained reports whether a font key names a chained role.
func isChained(key as string) {
    return strings.startsWith($key, "@");
}

# picksOf looks up each code point in the pick table of the chained role `key`.
func picksOf(kit as FontKit, key as string, chars as list of string) {
    match ($key) {
        when "@bold" { return picksIn($kit.bold.pick, $chars); }
        when "@italic" { return picksIn($kit.italic.pick, $chars); }
        when "@mono" { return picksIn($kit.mono.pick, $chars); }
        when "@heading" { return picksIn($kit.heading.pick, $chars); }
        else { return picksIn($kit.body.pick, $chars); }
    }
}

func picksIn(m as map of string to int, chars as list of string) {
    def out as list of int init [];
    for (def ch in $chars) {
        if (maps.has($m, $ch)) {
            $out[] = $m[$ch];
        } else {
            $out[] = -1;
        }
    }
    return $out;
}

# stdOf is the standard-14 font of a chained role (its slot 0).
func stdOf(kit as FontKit, key as string) {
    match ($key) {
        when "@bold" { return $kit.bold.std; }
        when "@italic" { return $kit.italic.std; }
        when "@mono" { return $kit.mono.std; }
        when "@heading" { return $kit.heading.std; }
        else { return $kit.body.std; }
    }
}

# substOf is the substitute a chained role draws for a character it lacks.
func substOf(kit as FontKit, key as string) {
    match ($key) {
        when "@bold" { return $kit.bold.subst; }
        when "@italic" { return $kit.italic.subst; }
        when "@mono" { return $kit.mono.subst; }
        when "@heading" { return $kit.heading.subst; }
        else { return $kit.body.subst; }
    }
}

func codepoints(chars as list of string) {
    def out as list of int init [];
    for (def ch in $chars) {
        $out[] = convert.toCodepoint($ch);
    }
    return $out;
}

# drawable returns `s` as the font `key` can draw it: a character none of the
# role's fonts has becomes the `unencodable` substitute ("" drops it). A plain
# role folds to WinAnsi, as before faces existed.
func drawable(kit as FontKit, key as string, s as string) {
    if (not isChained($key)) {
        return pdf.toWinAnsi($s, $kit.unenc);
    }
    def chars as list of string init strings.chars($s);
    def picks as list of int init picksOf($kit, $key, $chars);
    if (not lists.contains($picks, -1)) {
        return $s;
    }
    def subst as string init substOf($kit, $key);
    def out as list of string init [];
    for (def i in 0..len($chars)) {
        if ($picks[$i] < 0) {
            $out[] = $subst;
        } else {
            $out[] = $chars[$i];
        }
    }
    return strings.join($out, "");
}

# lostChars lists the characters of `s` the font `key` cannot draw (the ones
# `drawable` replaces), in order. A plain role is checked with one WinAnsi fold.
func lostChars(kit as FontKit, key as string, s as string) {
    def out as list of string init [];
    if (not isChained($key)) {
        if (len(pdf.toWinAnsi($s, "")) == len($s)) {
            return $out;
        }
        for (def ch in strings.chars($s)) {
            if (pdf.toWinAnsi($ch, "") == "") {
                $out[] = $ch;
            }
        }
        return $out;
    }
    def chars as list of string init strings.chars($s);
    def picks as list of int init picksOf($kit, $key, $chars);
    for (def i in 0..len($chars)) {
        if ($picks[$i] < 0) {
            $out[] = $chars[$i];
        }
    }
    return $out;
}

# runsOf splits drawable text of a chained role into runs one font draws. A
# character no font has (text that did not go through `drawable`) is skipped,
# the same in measuring and drawing.
func runsOf(kit as FontKit, key as string, s as string) {
    def chars as list of string init strings.chars($s);
    def picks as list of int init picksOf($kit, $key, $chars);
    def runs as list of KRun init [];
    def slot as int init -1;
    def parts as list of string init [];
    def gids as list of int init [];
    def cps as list of int init [];
    def units as int init 0;
    for (def i in 0..len($chars)) {
        def pk as int init $picks[$i];
        if ($pk < 0) {
            continue;
        }
        if ($pk // PICK_SLOT != $slot) {
            if ($slot >= 0) {
                $runs[] = KRun{
                    slot: $slot,
                    text: strings.join($parts, ""),
                    gids: $gids,
                    cps: $cps,
                    units: $units
                };
            }
            $slot = $pk // PICK_SLOT;
            $parts = [];
            $gids = [];
            $cps = [];
            $units = 0;
        }
        $parts[] = $chars[$i];
        $gids[] = ($pk // 65536) % 65536;
        $cps[] = ($pk // PICK_CP) % 2097152;
        $units = $units + $pk % 65536;
    }
    if ($slot >= 0) {
        $runs[] = KRun{
            slot: $slot,
            text: strings.join($parts, ""),
            gids: $gids,
            cps: $cps,
            units: $units
        };
    }
    return $runs;
}

# runWidth is one run's width in points: the AFM metrics for the standard-14
# slot, else the face's advances summed in font units and then scaled, as
# pdf.measureTextUnicode does, so a one-face run measures exactly as `pdf` would.
func runWidth(kit as FontKit, key as string, size as int, r as KRun) {
    if ($r.slot == 0) {
        return pdf.measureText(stdOf($kit, $key), $size, $r.text);
    }
    return ($r.units * $size) / $kit.faces[$r.slot - 1].upem;
}

# measureK is the width of drawable text in points in the font `key` names.
func measureK(kit as FontKit, key as string, size as int, s as string) {
    if (not isChained($key)) {
        return pdf.measureText($key, $size, $s);
    }
    def w as float init 0.0;
    for (def r in runsOf($kit, $key, $s)) {
        $w = $w + runWidth($kit, $key, $size, $r);
    }
    return $w;
}

# addTextOps appends the drawing operations for drawable text with its baseline
# starting at (x, y): one standard-14 Text op for a plain role, else one op per
# run, each run starting where the runs before it end (rounded to whole points).
# Called as `$ops = addTextOps($ops, ...)` the list is extended in place.
func addTextOps(
    ops as list of pdf.DrawOp,
    kit as FontKit,
    key as string,
    x as int,
    y as int,
    size as int,
    s as string) {
    if (not isChained($key)) {
        $ops[] = pdf.DrawOp.Text{x: $x, y: $y, font: $key, size: $size, str: $s};
        return $ops;
    }
    def w as float init 0.0;
    for (def r in runsOf($kit, $key, $s)) {
        def rx as int init $x + roundPt($w);
        if ($r.slot == 0) {
            $ops[] = pdf.DrawOp.Text{
                x: $rx,
                y: $y,
                font: stdOf($kit, $key),
                size: $size,
                str: $r.text
            };
        } else {
            $ops[] = pdf.DrawOp.Glyphs{
                x: $rx,
                y: $y,
                font: $kit.faces[$r.slot - 1].name,
                size: $size,
                gids: $r.gids,
                cps: $r.cps
            };
        }
        $w = $w + runWidth($kit, $key, $size, $r);
    }
    return $ops;
}

# charWidths is the width in points of each character of drawable text in a
# chained role (0 for one no font has).
func charWidths(kit as FontKit, key as string, size as int, chars as list of string) {
    def picks as list of int init picksOf($kit, $key, $chars);
    def out as list of float init [];
    for (def i in 0..len($chars)) {
        def pk as int init $picks[$i];
        if ($pk < 0) {
            $out[] = 0.0;
        } elseif ($pk // PICK_SLOT == 0) {
            $out[] = pdf.measureText(stdOf($kit, $key), $size, $chars[$i]);
        } else {
            $out[] = ($pk % 65536 * $size) / $kit.faces[$pk // PICK_SLOT - 1].upem;
        }
    }
    return $out;
}

# isFoldBreak reports whether a hard fold may break right after this character
# (pdf.foldLine's rule): a space or an identifier / URL seam.
func isFoldBreak(c as string) {
    return $c == " " or $c == "/" or $c == "." or $c == "-" or $c == "_";
}

# foldK hard-folds one line of drawable text to maxWidth, as pdf.foldLine does,
# in the font `key` names: a plain role is pdf.foldLine itself.
func foldK(kit as FontKit, key as string, size as int, text as string, maxWidth as int) {
    if (not isChained($key)) {
        return pdf.foldLine($key, $size, $text, $maxWidth);
    }
    def chars as list of string init strings.chars($text);
    def widths as list of float init charWidths($kit, $key, $size, $chars);
    def n as int init len($chars);
    def limit as float init convert.toFloat($maxWidth);
    def out as list of string init [];
    def start as int init 0;
    def curW as float init 0.0;
    def brk as int init -1;
    def i as int init 0;
    while ($i < $n) {
        def cw as float init $widths[$i];
        if ($i > $start and $curW + $cw > $limit) {
            if ($brk >= 0) {
                $out[] = strings.join($chars[$start..$brk + 1], "");
                $start = $brk + 1;
                $curW = sumWidths($widths, $start, $i);
            } else {
                $out[] = strings.join($chars[$start..$i], "");
                $start = $i;
                $curW = 0.0;
            }
            $brk = -1;
        }
        $curW = $curW + $cw;
        if (isFoldBreak($chars[$i])) {
            $brk = $i;
        }
        $i = $i + 1;
    }
    if ($start < $n) {
        $out[] = strings.join($chars[$start..$n], "");
    }
    if (len($out) == 0) {
        $out[] = "";
    }
    return $out;
}

# sumWidths is the total of widths[lo..hi).
func sumWidths(widths as list of float, lo as int, hi as int) {
    def w as float init 0.0;
    for (def k in $lo..$hi) {
        $w = $w + $widths[$k];
    }
    return $w;
}

# fitLine is a wrapped line as it goes on the page: itself, or hard-folded when
# it is still wider than the box (an unbreakable token).
func fitLine(kit as FontKit, key as string, size as int, ln as string, maxWidth as int) {
    if (measureK($kit, $key, $size, $ln) > convert.toFloat($maxWidth)) {
        return foldK($kit, $key, $size, $ln, $maxWidth);
    }
    def one as list of string init [$ln];
    return $one;
}

# wrapK word-wraps drawable text to maxWidth, as pdf.wrapText does, in the font
# `key` names: newlines are hard breaks, runs of spaces collapse, and a line still
# wider than the box is hard-folded. A plain role is pdf.wrapText itself.
func wrapK(kit as FontKit, key as string, size as int, str as string, maxWidth as int) {
    if (not isChained($key)) {
        return pdf.wrapText($key, $size, $str, $maxWidth);
    }
    def sp as float init measureK($kit, $key, $size, " ");
    def limit as float init convert.toFloat($maxWidth);
    def out as list of string init [];
    for (def seg in strings.split($str, "\n")) {
        def lines as list of string init [];
        def cur as string init "";
        def curW as float init 0.0;
        for (def w in strings.split($seg, " ")) {
            if ($w == "") {
                continue;
            }
            def ww as float init measureK($kit, $key, $size, $w);
            if ($cur == "") {
                $cur = $w;
                $curW = $ww;
            } elseif ($curW + $sp + $ww <= $limit) {
                $cur = $cur + " " + $w;
                $curW = $curW + $sp + $ww;
            } else {
                $lines[] = $cur;
                $cur = $w;
                $curW = $ww;
            }
        }
        $lines[] = $cur;
        for (def ln in $lines) {
            for (def piece in fitLine($kit, $key, $size, $ln, $maxWidth)) {
                $out[] = $piece;
            }
        }
    }
    return $out;
}

# RoleChain is one role's fonts in the order tried: slot 0 the standard-14 font,
# slot k the face table's face k - 1.
def struct RoleChain {
    slots as list of int
};

# A role's fallback list, wrapped so a list of them is not a nested list.
def struct RoleFaces {
    faces as list of pdf.LoadedFont
};

# The face table of a render and each chained role's chain over it.
def struct FaceSetup {
    faces as list of pdf.LoadedFont,
    chains as map of string to RoleChain
};

# faceSlot adds a face to the table unless it is there already and returns its
# slot (its index + 1). A face needs a resource name, one that is not a
# standard-14 font's (the page's /Font dictionary would hold both), and two
# different fonts cannot share one.
func faceSlot(setup as FaceSetup, lf as pdf.LoadedFont, field as string) {
    if ($lf.name == "") {
        treeFail("doctree: PdfOptions." + $field +
            " holds a face without a name (load it with pdf.loadFont)");
    }
    if (lists.contains(["Helvetica", "Courier", "Symbol", "ZapfDingbats"], $lf.name)) {
        treeFail("doctree: PdfOptions." + $field + " face '" + $lf.name +
            "' is named like a standard-14 font; give it another resource name");
    }
    for (def i in 0..len($setup.faces)) {
        if ($setup.faces[$i].name == $lf.name) {
            if ($setup.faces[$i].f.data != $lf.f.data) {
                treeFail("doctree: two different faces are named '" + $lf.name +
                    "'; each embedded face needs its own resource name (from pdf.loadFont)");
            }
            return $i + 1;
        }
    }
    return 0;
}

# setupFaces builds the face table of a render (every face of every role, each
# once, in role order then fallback order) and each role's chain. A role with a
# face starts with it; a role with only fallbacks starts with its standard-14
# font; a role with neither has no chain and stays plain.
func setupFaces(opts as PdfOptions) {
    def setup as FaceSetup init FaceSetup{faces: [], chains: {}};
    def roles as list of string init ["body", "bold", "italic", "mono", "heading"];
    def primary as list of pdf.LoadedFont init [
        $opts.bodyFace,
        $opts.boldFace,
        $opts.italicFace,
        $opts.monoFace,
        $opts.headingFace
    ];
    def fallbacks as list of RoleFaces init [
        RoleFaces{faces: $opts.bodyFallbacks},
        RoleFaces{faces: $opts.boldFallbacks},
        RoleFaces{faces: $opts.italicFallbacks},
        RoleFaces{faces: $opts.monoFallbacks},
        RoleFaces{faces: $opts.headingFallbacks}
    ];
    for (def r in 0..5) {
        def wanted as list of pdf.LoadedFont init [];
        def fields as list of string init [];
        def chain as RoleChain init RoleChain{slots: []};
        if ($primary[$r].name != "") {
            $wanted[] = $primary[$r];
            $fields[] = $roles[$r] + "Face";
        } elseif (len($fallbacks[$r].faces) > 0) {
            $chain.slots[] = 0;
        }
        for (def fb in $fallbacks[$r].faces) {
            $wanted[] = $fb;
            $fields[] = $roles[$r] + "Fallbacks";
        }
        for (def k in 0..len($wanted)) {
            def slot as int init faceSlot($setup, $wanted[$k], $fields[$k]);
            if ($slot == 0) {
                $setup.faces[] = $wanted[$k];
                $slot = len($setup.faces);
            }
            $chain.slots[] = $slot;
        }
        if (len($chain.slots) > 0) {
            $setup.chains[$roles[$r]] = $chain;
        }
    }
    return $setup;
}

# The characters a render may draw, collected once so each face is asked for
# its glyphs in one call rather than one per word.
def struct CharSet {
    seen as map of string to bool,
    chars as list of string
};

func addChars(set as CharSet, s as string) {
    for (def ch in strings.chars($s)) {
        if (not maps.has($set.seen, $ch)) {
            $set.seen[$ch] = true;
            $set.chars[] = $ch;
        }
    }
    return $set;
}

# collectChars gathers every character of a subtree's strings: what the layout
# draws comes from these (text, titles, labels, a capitalised admonition kind)
# or from the renderer's own ASCII (markers, brackets).
func collectChars(set as CharSet, n as Node) {
    $set = addChars($set, $n.text);
    $set = addChars($set, $n.title);
    $set = addChars($set, $n.lang);
    $set = addChars($set, strings.upper($n.lang));
    if ($n.kind == "ref") {
        # A ref whose target is missing draws its `#id`.
        $set = addChars($set, $n.url);
    }
    for (def k in $n.attrs) {
        $set = addChars($set, $n.attrs[$k]);
    }
    for (def c in $n.children) {
        $set = collectChars($set, $c);
    }
    return $set;
}

# buildKit resolves every chained role against the document's characters: one
# glyph-id and one advance lookup per face for the whole document, then a pick
# table per role. Roles without faces stay plain.
func buildKit(opts as PdfOptions, setup as FaceSetup, doc as Node) {
    def kit as FontKit init plainKit($opts);
    def set as CharSet init CharSet{seen: {}, chars: []};
    def ascii as list of string init [];
    for (def cp in 32..127) {
        $ascii[] = convert.fromCodepoint($cp);
    }
    $set = addChars($set, strings.join($ascii, "") + "\t\n\r");
    $set = addChars($set, $opts.unencodable);
    for (def k in $opts.admonitionLabels) {
        $set = addChars($set, $opts.admonitionLabels[$k]);
    }
    $set = collectChars($set, $doc);
    def cps as list of int init codepoints($set.chars);
    def chars as list of string init $set.chars;
    def glyphs as list of FaceGlyphs init [];
    for (def lf in $setup.faces) {
        def gids as list of int init font.glyphIds($lf.f, $cps);
        $glyphs[] = FaceGlyphs{gids: $gids, advs: font.advances($lf.f, $gids)};
        $kit.faces[] = FaceMetrics{name: $lf.name, upem: font.unitsPerEm($lf.f)};
    }
    # WinAnsi coverage, needed only by a role whose chain starts with its
    # standard-14 font.
    def enc as list of bool init [];
    for (def r in $setup.chains) {
        if ($setup.chains[$r].slots[0] == 0 and len($enc) == 0) {
            for (def ch in $set.chars) {
                $enc[] = pdf.toWinAnsi($ch, "") != "";
            }
        }
    }
    def space as int init lists.indexOf($cps, 32);
    for (def r in $setup.chains) {
        def rf as RoleFont init pickRole($setup.chains[$r], $chars, $cps, $glyphs, $enc, $space);
        $rf.subst = substFor($rf.pick, $opts.unencodable);
        match ($r) {
            when "body" {
                $rf.std = $opts.bodyFont;
                $kit.body = $rf;
            }
            when "bold" {
                $rf.std = $opts.boldFont;
                $kit.bold = $rf;
            }
            when "italic" {
                $rf.std = $opts.italicFont;
                $kit.italic = $rf;
            }
            when "mono" {
                $rf.std = $opts.monoFont;
                $kit.mono = $rf;
            }
            else {
                $rf.std = $opts.headingFont;
                $kit.heading = $rf;
            }
        }
    }
    return $kit;
}

# pickRole builds a chained role's pick table: each code point goes to the first
# font of the chain that has it. A tab, newline or carriage return draws as the
# face's space, as the standard-14 fonts draw it blank.
func pickRole(
    chain as RoleChain,
    chars as list of string,
    cps as list of int,
    glyphs as list of FaceGlyphs,
    enc as list of bool,
    space as int) {
    def pick as map of string to int init {};
    for (def i in 0..len($cps)) {
        def cp as int init $cps[$i];
        def at as int init $i;
        if ($cp == 9 or $cp == 10 or $cp == 13) {
            $at = $space;
        }
        def pk as int init pickOne($chain, $i, $at, $glyphs, $enc);
        if ($pk >= 0) {
            # The code point the glyph stands for: one glyph id has one
            # ToUnicode entry, so a tab drawn as the space glyph must not
            # claim it (every space would copy as a tab).
            $pk = $pk + $cps[$at] * PICK_CP;
        }
        $pick[$chars[$i]] = $pk;
    }
    return RoleFont{std: "", chained: true, pick: $pick, subst: ""};
}

# pickOne is the pick of the code point at index `i` (drawn as the one at `at`):
# the first font of the chain that has it, or -1.
func pickOne(
    chain as RoleChain,
    i as int,
    at as int,
    glyphs as list of FaceGlyphs,
    enc as list of bool) {
    for (def slot in $chain.slots) {
        if ($slot == 0 and $enc[$i]) {
            return 0;
        }
        if ($slot > 0 and $glyphs[$slot - 1].gids[$at] != 0) {
            def gid as int init $glyphs[$slot - 1].gids[$at];
            return $slot * PICK_SLOT + $gid * 65536 + $glyphs[$slot - 1].advs[$at] % 65536;
        }
    }
    return -1;
}

# substFor is the part of the `unencodable` substitute a role can draw.
func substFor(pick as map of string to int, unenc as string) {
    def out as list of string init [];
    for (def ch in strings.chars($unenc)) {
        if (maps.has($pick, $ch) and $pick[$ch] >= 0) {
            $out[] = $ch;
        }
    }
    return strings.join($out, "");
}

# usedFaces lists the faces some page drew glyphs from, in face-table order, so a
# fallback the document never needed is not embedded.
func usedFaces(faces as list of pdf.LoadedFont, pages as list of pdf.Page) {
    def used as map of string to bool init {};
    for (def pg in $pages) {
        for (def gu in $pg.glyphUses) {
            $used[$gu.font] = true;
        }
        if (len($used) == len($faces)) {
            break;
        }
    }
    def out as list of pdf.LoadedFont init [];
    for (def f in $faces) {
        if (maps.has($used, $f.name)) {
            $out[] = $f;
        }
    }
    return $out;
}

# --- internal layout state -----------------------------------------

# One styled word: the word text plus the font it renders in (a font key: the
# standard-14 name, or "@" + the role for a role drawn in embedded faces). All words
# on a line share a point size, so widths add up without per-word size bookkeeping.
# `glue` marks a word the source wrote with no space before it, where one inline
# node ends and the next begins (`code`, -> "code" + ","): it is drawn against the
# word before it, and a line never breaks between them. `tight` marks a piece of a
# CJK run in an embedded face: no space before it, but a line may break there.
# `role` is the word's font role and `lost` the source word when some of its
# characters cannot be drawn (for the report), else "". A word of a link
# carries the link's number (`link`, 0 for none) and its `uri` or `dest`;
# `anchors` are the ids that land at the word's line.
def struct IWord {
    text as string,
    font as string,
    width as float,
    glue as bool,
    tight as bool,
    role as string,
    lost as string,
    carried as list of LostRun,
    uri as string,
    dest as string,
    link as int,
    anchors as list of string
};

# Source words dropped whole in one font and role, reported with a word drawn
# later: the characters are checked against the font they were dropped in.
def struct LostRun {
    text as string,
    font as string,
    role as string
};

# The running layout: the page being filled, the pen `y` (the top of the next
# line, decreasing down the page), the current left `x` / content `width`
# (widened / narrowed by lists and quotes). The finished document is NOT
# threaded through here - `done` collects the pages a call finalised (flushed)
# so the caller can fold them into the document, instead of deep-copying the
# whole growing `pdf.Document` at every render-function boundary. `pageNo` is
# the count of finished pages (the 0-based index of the page being built, what
# a bookmark points at); `bks` collects any bookmarks the subtree produced and
# `missing` any characters it could not draw. `kit` holds the fonts. `anchors`
# are the ids waiting for the next line placed, `dests` the destinations they
# became. A tagged layout (`opts.tagged`) adds the structure elements and
# children of the block being laid out (`elems`, `kids`; `elemBase` is the
# index of the first), the open elements (`stack`, their tags in `tagStack`),
# the next MCID on the page and whether marked content is begun (`marked`).
def struct Layout {
    page as pdf.Page,
    y as int,
    x as int,
    width as int,
    opts as PdfOptions,
    pageNo as int,
    done as list of pdf.Page,
    bks as list of pdf.OutlineEntry,
    # URL -> a byte-free copy of the registered image (name + pixel dims only).
    # The real bytes live once in the document's `images`; carrying only this
    # light copy keeps the per-block Layout deep-copy off the image bytes.
    placements as map of string to pdf.Image,
    kit as FontKit,
    missing as list of MissingGlyph,
    anchors as list of string,
    dests as list of pdf.NamedDest,
    elems as list of pdf.StructElem,
    kids as list of pdf.StructKid,
    elemBase as int,
    stack as list of int,
    tagStack as list of string,
    mcid as int,
    marked as bool
};

# roundPt rounds a measured (float) width to whole points for integer placement.
func roundPt(v as float) {
    return math.round($v);
}

# lineH is the line advance for a point size (1.4x, the usual single-spaced ratio).
func lineH(size as int) {
    return ($size * 7) // 5;
}

# checkPdfOptions rejects page geometry no layout can use: a non-positive body
# size or image dpi, negative spacing, or a text area (inside the margins) narrower or lower
# than MIN_PDF_COLUMN or lower than one body line.
func checkPdfOptions(opts as PdfOptions) {
    if ($opts.bodySize < 1) {
        treeFail("doctree: PdfOptions.bodySize must be at least 1, got " +
            convert.toString($opts.bodySize));
    }
    if ($opts.imageDpi < 1) {
        treeFail("doctree: PdfOptions.imageDpi must be at least 1 (default 96), got " +
            convert.toString($opts.imageDpi));
    }
    if ($opts.margin < 0) {
        treeFail("doctree: PdfOptions.margin must not be negative, got " +
            convert.toString($opts.margin));
    }
    if ($opts.tablePad < 0) {
        treeFail("doctree: PdfOptions.tablePad must not be negative, got " +
            convert.toString($opts.tablePad));
    }
    def w as int init $opts.pageWidth - 2 * $opts.margin;
    def h as int init usableHeight($opts);
    if ($w < MIN_PDF_COLUMN or $h < MIN_PDF_COLUMN or $h < lineH($opts.bodySize)) {
        treeFail("doctree: PdfOptions page " + convert.toString($opts.pageWidth) + "x" +
            convert.toString($opts.pageHeight) + " with margin " +
            convert.toString($opts.margin) + " leaves a " + convert.toString($w) + "x" +
            convert.toString($h) + "pt text area; it needs at least " +
            convert.toString(MIN_PDF_COLUMN) + "pt each way and one body line");
    }
}

# blockGap is the vertical space left after each block.
func blockGap(opts as PdfOptions) {
    return ($opts.bodySize * 3) // 5;
}

# usableHeight is the tallest a block can be on a page: the full height less the
# top and bottom margins. An image is capped to this so it always fits one page.
func usableHeight(opts as PdfOptions) {
    return $opts.pageHeight - 2 * $opts.margin;
}

# pxToPoints converts a pixel length to whole points at the given dpi (72 pt per
# inch), at least one. checkPdfOptions has refused a dpi under 1.
func pxToPoints(px as int, dpi as int) {
    return atLeastOne($px * 72 // $dpi);
}

# atLeastOne is a length in points an image can be drawn with.
func atLeastOne(n as int) as int {
    if ($n < 1) {
        return 1;
    }
    return $n;
}

# headingSize maps a heading level (1-6) to a point size.
func headingSize(level as int, opts as PdfOptions) {
    match ($level) {
        when 1 { return 22; }
        when 2 { return 17; }
        when 3 { return 14; }
        when 4 { return 13; }
        when 5 { return 12; }
        else { return $opts.bodySize; }
    }
}

# buildDoc creates the document carrying the option's metadata (each unset "" is
# left out), for renderPdfDoc to fold the laid-out pages into.
func buildDoc(opts as PdfOptions) {
    def doc as pdf.Document init pdf.document();
    if ($opts.title != "") {
        $doc = pdf.info($doc, "Title", $opts.title);
    }
    if ($opts.author != "") {
        $doc = pdf.info($doc, "Author", $opts.author);
    }
    if ($opts.subject != "") {
        $doc = pdf.info($doc, "Subject", $opts.subject);
    }
    if ($opts.keywords != "") {
        $doc = pdf.info($doc, "Keywords", $opts.keywords);
    }
    if ($opts.creator != "") {
        $doc = pdf.info($doc, "Creator", $opts.creator);
    }
    if ($opts.producer != "") {
        $doc = pdf.info($doc, "Producer", $opts.producer);
    }
    return $doc;
}

# withMeta is `opts` with each empty Info field taken from the document's
# metadata: the title, the authors and keywords joined with ", ", the subtitle
# as the subject. A field the options set wins.
func withMeta(opts as PdfOptions, m as Meta) as PdfOptions {
    def out as PdfOptions init $opts;
    if ($out.title == "") {
        $out.title = $m.title;
    }
    if ($out.author == "") {
        $out.author = strings.join($m.authors, ", ");
    }
    if ($out.subject == "") {
        $out.subject = $m.subtitle;
    }
    if ($out.keywords == "") {
        $out.keywords = strings.join($m.keywords, ", ");
    }
    return $out;
}

func newLayout(opts as PdfOptions) {
    return Layout{
        page: pdf.page($opts.pageWidth, $opts.pageHeight),
        y: $opts.pageHeight - $opts.margin,
        x: $opts.margin,
        width: $opts.pageWidth - 2 * $opts.margin,
        opts: $opts,
        pageNo: 0,
        done: [],
        bks: [],
        placements: {},
        kit: plainKit($opts),
        missing: [],
        anchors: [],
        dests: [],
        elems: [],
        kids: [],
        elemBase: 0,
        stack: [],
        tagStack: [],
        mcid: 0,
        marked: false
    };
}

# noteLost records, for the report, every character of `raw` the font `key`
# cannot draw, at the page being built and the baseline `y`.
func noteLost(state as Layout, key as string, role as string, raw as string, y as int) {
    for (def ch in lostChars($state.kit, $key, $raw)) {
        $state.missing[] = MissingGlyph{
            char: $ch,
            codepoint: convert.toCodepoint($ch),
            role: $role,
            pageNr: $state.pageNo + 1,
            y: $y,
            context: $raw
        };
    }
    return $state;
}

# drawOn applies a batch of drawing operations to the page being built: one call
# into `pdf` for a run of text instead of one per word.
func drawOn(state as Layout, ops as list of pdf.DrawOp) {
    if (len($ops) > 0) {
        $state.page = pdf.draw($state.page, $ops);
    }
    return $state;
}

# flushPage finalises the current page (handing it up in `done` for the caller
# to fold into the document) and starts a fresh one, preserving the current
# indent (x / width) so a block split across a page break keeps its column.
func flushPage(state as Layout) {
    $state = markEnd($state);
    $state.mcid = 0;
    $state.done[] = $state.page;
    $state.page = pdf.page($state.opts.pageWidth, $state.opts.pageHeight);
    $state.y = $state.opts.pageHeight - $state.opts.margin;
    $state.pageNo = $state.pageNo + 1;
    return $state;
}

# needsBreak reports whether `needed` points no longer fit above the bottom margin
# on a page that already holds content (an over-tall line on a fresh page is
# placed anyway, so it cannot loop). Callers then `flushPage`; a bool test keeps
# the Layout from being copied on every call that does not break.
func needsBreak(state as Layout, needed as int) {
    def top as int init $state.opts.pageHeight - $state.opts.margin;
    return $state.y - $needed < $state.opts.margin and $state.y < $top;
}

# --- inline layout (styled word wrapping) --------------------------

# roleForInline is the font role of one inline node's kind: text / link / image
# -> body, strong -> bold, emphasis -> italic, codespan -> mono.
func roleForInline(node as Node) {
    match (typeOf($node)) {
        when "strong" { return "bold"; }
        when "emphasis", "cite" { return "italic"; }
        when "codespan", "math_inline" { return "mono"; }
        else { return "body"; }
    }
}

# inlineText is one inline node's display text (plainText); an image renders its alt in brackets.
func inlineText(node as Node) {
    if (typeOf($node) == "image") {
        def alt as string init text($node);
        if (len($alt) == 0) {
            return "[image]";
        }
        return "[" + $alt + "]";
    }
    if (typeOf($node) == "footnote_ref" or typeOf($node) == "citation_ref") {
        return noteLabel($node);
    }
    return plainText($node);
}

# inlineWords flattens inline nodes into styled words (split on spaces), each tagged
# with the font its run renders in. The source's spaces decide the spacing: a word
# that continues the previous node's text with no space between (the comma after
# a code span, the `(` before an emphasis) is glued to it, not set off by a space.
# In an embedded face a run of CJK characters is split into one piece per
# character, so a line can break inside it as CJK text breaks.
func inlineWords(nodes as list of Node, kit as FontKit) {
    return inlineWordsAs($nodes, $kit, "");
}

# inlineWordsAs is inlineWords with every word set in one role (a definition
# term in bold); "" keeps each node's own.
func inlineWordsAs(nodes as list of Node, kit as FontKit, forceRole as string) {
    def out as list of IWord init [];
    # Whether the text so far ends in a non-space, so the next node's first word
    # continues it.
    def joined as bool init false;
    def bodyKey as string init fontKey($kit, "body");
    # Source words dropped whole (every character undrawable, substitute ""):
    # reported with the next word drawn, else the last one, each run under
    # the font and role it was dropped in.
    def pending as list of LostRun init [];
    # Ids of runs that drew no word, for the next word drawn.
    def anchors as list of string init [];
    def split as IRuns init inlineRuns($nodes, $forceRole, IRuns{runs: [], seq: 0, anchors: []});
    for (def ir in $split.runs) {
        for (def a in $ir.anchors) {
            $anchors[] = $a;
        }
        # A hard line break is a sentinel word packLines turns into a line end;
        # no other word holds a "\n" (plainText).
        if ($ir.brk) {
            $out[] = IWord{
                text: "\n",
                font: $bodyKey,
                width: 0.0,
                glue: false,
                tight: false,
                role: "body",
                lost: "",
                carried: [],
                uri: "",
                dest: "",
                link: 0,
                anchors: []
            };
            $joined = false;
            continue;
        }
        def role as string init $ir.role;
        def f as string init fontKey($kit, $role);
        def raw as string init $ir.text;
        def t as string init drawable($kit, $f, $raw);
        def parts as list of string init strings.split($t, " ");
        # The source words, named in the report for a word that lost a
        # character. They pair with `parts` one to one unless the substitute
        # holds a space; then the node's first word reports the whole node.
        def rawParts as list of string init [];
        def whole as bool init false;
        if ($t != $raw) {
            $rawParts = strings.split($raw, " ");
            $whole = len($rawParts) != len($parts);
        }
        for (def k in 0..len($parts)) {
            def lost as string init "";
            if ($whole) {
                $lost = $raw;
                $whole = false;
                $rawParts = [];
            } elseif (len($rawParts) > 0 and $rawParts[$k] != $parts[$k]) {
                $lost = $rawParts[$k];
            }
            if (len($parts[$k]) == 0) {
                $pending = withLost($pending, $lost, $f, $role);
                continue;
            }
            # Runs dropped in this word's font and role read as one context
            # with it; the others are reported under their own.
            def carried as list of LostRun init [];
            for (def run in $pending) {
                if ($run.font == $f and $run.role == $role) {
                    $lost = joinLost($run.text, $lost);
                } else {
                    $carried[] = $run;
                }
            }
            $pending = [];
            def pieces as list of string init cjkPieces($f, $parts[$k]);
            for (def q in 0..len($pieces)) {
                # The first piece carries the report.
                $out[] = IWord{
                    text: $pieces[$q],
                    font: $f,
                    width: 0.0,
                    glue: $q == 0 and $k == 0 and $joined,
                    tight: $q > 0,
                    role: $role,
                    lost: $lost,
                    carried: $carried,
                    uri: $ir.uri,
                    dest: $ir.dest,
                    link: $ir.link,
                    anchors: $anchors
                };
                $lost = "";
                $carried = [];
                $anchors = [];
            }
        }
        if (len($t) > 0) {
            $joined = not strings.endsWith($t, " ");
        }
    }
    if (len($pending) > 0) {
        def last as int init len($out) - 1;
        while ($last >= 0 and $out[$last].text == "\n") {
            $last = $last - 1;
        }
        if ($last >= 0) {
            for (def run in $pending) {
                if ($run.font == $out[$last].font and $run.role == $out[$last].role) {
                    $out[$last].lost = joinLost($out[$last].lost, $run.text);
                } else {
                    $out[$last].carried[] = $run;
                }
            }
        } else {
            # Nothing of the run is drawn: an empty word carries the report,
            # in the font and role of the first run dropped.
            $out[] = IWord{
                text: "",
                font: $pending[0].font,
                width: 0.0,
                glue: false,
                tight: false,
                role: $pending[0].role,
                lost: $pending[0].text,
                carried: $pending[1..],
                uri: "",
                dest: "",
                link: 0,
                anchors: []
            };
        }
    }
    # Ids no word was drawn after land with the last word, or with an empty
    # one when the content draws nothing.
    for (def a in $split.anchors) {
        $anchors[] = $a;
    }
    if (len($anchors) > 0) {
        def last as int init len($out) - 1;
        while ($last >= 0 and $out[$last].text == "\n") {
            $last = $last - 1;
        }
        if ($last >= 0) {
            for (def a in $anchors) {
                $out[$last].anchors[] = $a;
            }
        } else {
            $out[] = IWord{
                text: "",
                font: $bodyKey,
                width: 0.0,
                glue: false,
                tight: false,
                role: "body",
                lost: "",
                carried: [],
                uri: "",
                dest: "",
                link: 0,
                anchors: $anchors
            };
        }
    }
    return $out;
}

# withLost adds a source word dropped in `font` and `role` to the pending
# runs, joining it to the last run when that was dropped in the same.
func withLost(runs as list of LostRun, word as string, font as string, role as string) {
    if ($word == "") {
        return $runs;
    }
    def out as list of LostRun init $runs;
    def n as int init len($out);
    if ($n > 0 and $out[$n - 1].font == $font and $out[$n - 1].role == $role) {
        $out[$n - 1].text = joinLost($out[$n - 1].text, $word);
        return $out;
    }
    $out[] = LostRun{text: $word, font: $font, role: $role};
    return $out;
}

# joinLost joins two source words (either may be "") for a lost-character report.
func joinLost(a as string, b as string) {
    if ($a == "") {
        return $b;
    }
    if ($b == "") {
        return $a;
    }
    return $a + " " + $b;
}

# cjkPieces splits a word in an embedded face at every East-Asian wide character,
# each of which stands alone (CJK text breaks between any two of them); other
# characters stay together. A standard-14 word stays whole.
func cjkPieces(key as string, word as string) {
    def out as list of string init [];
    if (not isChained($key) or encoding.isAscii(encoding.encode("utf-8", $word))) {
        $out[] = $word;
        return $out;
    }
    def cur as string init "";
    for (def ch in strings.chars($word)) {
        if (isWideRune(convert.toCodepoint($ch))) {
            if ($cur != "") {
                $out[] = $cur;
            }
            $out[] = $ch;
            $cur = "";
        } else {
            $cur = $cur + $ch;
        }
    }
    if ($cur != "") {
        $out[] = $cur;
    }
    return $out;
}

# measureWords measures each word at `size` (caching the width on it) and folds
# a word wider than `maxWidth` (a long URL, a hash) into pieces that fit, as a
# code line is folded: after a space or an identifier / URL seam where one
# fits, else between characters. The pieces after the first are `tight`, so a
# line may break between them and no space is set where it does not.
func measureWords(words as list of IWord, size as int, maxWidth as int, kit as FontKit) {
    def out as list of IWord init [];
    # Body text repeats its words, so each font and text is measured once per
    # paragraph; the cache lives as long as this call.
    def widths as map of string to float init {};
    for (def w in $words) {
        if ($w.text == "\n") {
            $out[] = $w;
            continue;
        }
        def key as string init $w.font + "\u0000" + $w.text;
        if (maps.has($widths, $key)) {
            $w.width = $widths[$key];
        } else {
            $w.width = measureK($kit, $w.font, $size, $w.text);
            $widths[$key] = $w.width;
        }
        if ($w.width <= convert.toFloat($maxWidth)) {
            $out[] = $w;
            continue;
        }
        def first as bool init true;
        for (def piece in foldK($kit, $w.font, $size, $w.text, $maxWidth)) {
            def p as IWord init $w;
            $p.text = $piece;
            $p.width = measureK($kit, $w.font, $size, $piece);
            if (not $first) {
                $p.glue = false;
                $p.tight = true;
                $p.lost = "";
                $p.carried = [];
                $p.anchors = [];
            }
            $first = false;
            $out[] = $p;
        }
    }
    return $out;
}

# packLines greedily packs styled words into lines that fit `maxWidth` at `size`.
# A word and the glued words after it are one unit for the fit, so a line never
# breaks between a code span and the comma that follows it. A word wider than
# the line is folded first (measureWords).
func packLines(words as list of IWord, size as int, maxWidth as int, kit as FontKit) {
    def ws as list of IWord init measureWords($words, $size, $maxWidth, $kit);
    def lines as list of list of IWord init [];
    def cur as list of IWord init [];
    def curW as float init 0.0;
    def sp as float init measureK($kit, fontKey($kit, "body"), $size, " ");
    def n as int init len($ws);
    def i as int init 0;
    while ($i < $n) {
        if ($ws[$i].text == "\n") {
            $lines[] = $cur;
            def empty as list of IWord init [];
            $cur = $empty;
            $curW = 0.0;
            $i = $i + 1;
            continue;
        }
        # Gather the unit; measureWords cached each word's width on it, which
        # placeInlineLines reads too.
        def unit as list of IWord init [];
        def uw as float init 0.0;
        def tight as bool init $ws[$i].tight;
        def j as int init $i;
        while ($j < $n and ($j == $i or $ws[$j].glue)) {
            def w as IWord init $ws[$j];
            $uw = $uw + $w.width;
            $unit[] = $w;
            $j = $j + 1;
        }
        $i = $j;
        def add as float init $uw;
        if (len($cur) > 0 and not $tight) {
            $add = $uw + $sp;
        }
        if (len($cur) > 0 and $curW + $add > $maxWidth) {
            $lines[] = $cur;
            $cur = $unit;
            $curW = $uw;
        } else {
            for (def w in $unit) {
                $cur[] = $w;
            }
            $curW = $curW + $add;
        }
    }
    if (len($cur) > 0) {
        $lines[] = $cur;
    }
    return $lines;
}

# Packed carries packLines' output: a struct parameter is borrowed, a bare
# `list of list` would be copied on every call.
def struct Packed {
    lines as list of list of IWord
};

# placeInlineLines draws already-packed styled lines at the current pen, advancing y
# and paginating per line. The words of a page go to `pdf` in one batch. A link
# gets one annotation per line it is on, over its words there; the ids queued
# and those of the line's words land at the line.
func placeInlineLines(state as Layout, lines as Packed, size as int) {
    def lh as int init lineH($size);
    def sp as int init roundPt(measureK($state.kit, fontKey($state.kit, "body"), $size, " "));
    def ops as list of pdf.DrawOp init [];
    # Tagged: the link whose Link element is open (0: none) and the element.
    def tagged as bool init $state.opts.tagged;
    def openLink as int init 0;
    def linkElem as int init -1;
    # How long the link's text is so far, for its alternative text.
    def said as int init 0;
    for (def line in $lines.lines) {
        if (needsBreak($state, $lh)) {
            $state = drawOn($state, $ops);
            $ops = [];
            $state = flushPage($state);
        }
        if (len($state.anchors) > 0) {
            $state = landAnchors($state);
        }
        def baseline as int init $state.y - $size;
        def cx as int init $state.x;
        def first as bool init true;
        # The link being drawn (0: none), where its piece on this line starts
        # and ends, and one of its words.
        def cur as int init 0;
        def x0 as int init 0;
        def x1 as int init 0;
        def lw as IWord;
        for (def w in $line) {
            if (not $first and not $w.glue and not $w.tight) {
                $cx = $cx + $sp;
            }
            $first = false;
            if ($w.link != $cur) {
                if ($cur != 0 and $tagged) {
                    $state = drawOn($state, $ops);
                    $ops = [];
                    def kid as pdf.StructKid init annotKid($state, $linkElem);
                    $state = drawOn($state, [linkOp($lw, $x0, $x1, $baseline, $size)]);
                    $state.kids[] = $kid;
                } elseif ($cur != 0) {
                    $ops[] = linkOp($lw, $x0, $x1, $baseline, $size);
                }
                $cur = $w.link;
                $x0 = $cx;
                $lw = $w;
            }
            # Tagged: a link's words are the content of its Link element.
            if ($tagged and $w.link != $openLink) {
                $state = drawOn($state, $ops);
                $ops = [];
                if ($openLink != 0) {
                    $state = tagClose($state);
                }
                $openLink = $w.link;
                if ($openLink != 0) {
                    $linkElem = nextElem($state);
                    $said = 0;
                    $state = tagOpen($state, "Link");
                }
            }
            if ($w.text != "") {
                if ($tagged) {
                    $state = markBegin($state);
                }
                if ($openLink != 0) {
                    # The alt text is the source's, characters the font lacks too.
                    def word as string init $w.text;
                    if ($w.lost != "") {
                        $word = $w.lost;
                    }
                    $state = addAlt($state, $linkElem, $said, $word, $w.glue or $w.tight);
                    $said = $said + len($word) + 1;
                }
                $ops = addTextOps($ops, $state.kit, $w.font, $cx, $baseline, $size, $w.text);
            }
            for (def run in $w.carried) {
                $state = noteLost($state, $run.font, $run.role, $run.text, $baseline);
            }
            if ($w.lost != "") {
                $state = noteLost($state, $w.font, $w.role, $w.lost, $baseline);
            }
            for (def a in $w.anchors) {
                $state.dests[] = pdf.NamedDest{name: $a, page: $state.pageNo, y: $state.y};
            }
            $cx = $cx + roundPt($w.width);
            $x1 = $cx;
        }
        if ($cur != 0 and $tagged) {
            $state = drawOn($state, $ops);
            $ops = [];
            def kid as pdf.StructKid init annotKid($state, $linkElem);
            $state = drawOn($state, [linkOp($lw, $x0, $x1, $baseline, $size)]);
            $state.kids[] = $kid;
        } elseif ($cur != 0) {
            $ops[] = linkOp($lw, $x0, $x1, $baseline, $size);
        }
        $state.y = $state.y - $lh;
    }
    $state = drawOn($state, $ops);
    if ($openLink != 0) {
        $state = tagClose($state);
    }
    return $state;
}

# placePlainLines draws single-font wrapped lines (headings, code) at the current
# pen. `lost` pairs with `lines`: the source line to report for a line that lost a
# character, else "" (an empty list when nothing was lost).
func placePlainLines(
    state as Layout,
    lines as list of string,
    font as string,
    size as int,
    xOffset as int,
    role as string,
    lost as list of string) {
    def lh as int init lineH($size);
    def ops as list of pdf.DrawOp init [];
    for (def i in 0..len($lines)) {
        if (needsBreak($state, $lh)) {
            $state = drawOn($state, $ops);
            $ops = [];
            $state = flushPage($state);
        }
        $state = landAnchors($state);
        $state = markBegin($state);
        def baseline as int init $state.y - $size;
        def x as int init $state.x + $xOffset;
        $ops = addTextOps($ops, $state.kit, $font, $x, $baseline, $size, $lines[$i]);
        if ($i < len($lost) and $lost[$i] != "") {
            $state = noteLost($state, $font, $role, $lost[$i], $baseline);
        }
        $state.y = $state.y - $lh;
    }
    $state = drawOn($state, $ops);
    return $state;
}

# --- block renderers ------------------------------------------------

# headingBg returns the background fill configured for a heading level (off if the
# level has no configured style).
func headingBg(opts as PdfOptions, level as int) {
    if ($level - 1 < len($opts.headingStyles)) {
        return $opts.headingStyles[$level - 1].background;
    }
    return noFill();
}

func renderHeading(state as Layout, node as Node) {
    def lvl as int init level($node);
    # A level-1 heading starts a fresh page (unless the page is still empty), so each
    # top-level section begins on its own page.
    if ($lvl == 1 and $state.y < $state.opts.pageHeight - $state.opts.margin) {
        $state = flushPage($state);
    }
    def size as int init headingSize($lvl, $state.opts);
    # A number `number` set is printed in front of the text, as HTML does.
    def raw as string init numberedText(numberOf($node), plainText($node));
    def font as string init fontKey($state.kit, "heading");
    def htext as string init drawable($state.kit, $font, $raw);
    def lines as list of string init wrapK($state.kit, $font, $size, $htext, $state.width);
    def blockH as int init len($lines) * lineH($size);
    if (needsBreak($state, $blockH)) {
        $state = flushPage($state);
    }
    # The heading's ids (renderBlock queued its own) and those of the inline
    # nodes it draws as text land at its first line.
    for (def c in children($node)) {
        $state = pendTree($state, $c);
    }
    $state = landAnchors($state);
    # Record a bookmark for this heading when its level is within the option's
    # bookmark depth. The page it lands on is the one being built (`pageNo`, its
    # 0-based index once added), and `y` is already in PDF coordinates.
    #
    # The bookmark takes the *unsanitised* heading. A bookmark is read by the
    # viewer rather than drawn in a font, so `pdf` writes it as UTF-16BE and it
    # carries any script; the WinAnsi fold above exists because the standard-14
    # fonts cannot draw those glyphs, which is a constraint on the page and not
    # on the sidebar. A Cyrillic heading reads as itself in the outline even
    # where the page beneath it shows the substitute.
    if ($state.opts.bookmarkLevel > 0 and $lvl <= $state.opts.bookmarkLevel) {
        $state.bks[] = pdf.OutlineEntry{title: $raw, page: $state.pageNo, y: $state.y, level: $lvl};
    }
    # Optional shaded background bar behind the heading (drawn before the text; the
    # colour is reset to black so the text and later content stay black).
    $state = tagOpen($state, "H{$lvl}");
    def bg as Fill init headingBg($state.opts, $lvl);
    if ($bg.on) {
        $state = artifactBegin($state);
        $state.page = fillRect(
            $state.page,
            $state.x - 3,
            $state.y - $blockH + 2,
            $state.width + 6,
            $blockH + 2,
            $bg);
        $state = artifactEnd($state);
    }
    # The heading names any character it could not draw at its first line.
    def lost as list of string init [];
    if ($htext != $raw) {
        $lost[] = $raw;
    }
    $state = placePlainLines($state, $lines, $font, $size, 0, "heading", $lost);
    $state = tagClose($state);
    return $state;
}

func renderParagraph(state as Layout, node as Node) {
    def size as int init $state.opts.bodySize;
    def words as list of IWord init inlineWords(children($node), $state.kit);
    def lines as Packed init Packed{lines: packLines($words, $size, $state.width, $state.kit)};
    $state = tagOpen($state, "P");
    $state = placeInlineLines($state, $lines, $size);
    $state = tagClose($state);
    return $state;
}

# renderDefList lays out a definition list: each term in bold, each definition
# flowed in an indented column beneath it.
func renderDefList(state as Layout, node as Node) {
    def indent as int init 18;
    for (def c in children($node)) {
        def size as int init $state.opts.bodySize;
        $state = pendIds($state, $c);
        if (typeOf($c) == "def_term") {
            def words as list of IWord init inlineWordsAs(children($c), $state.kit, "bold");
            def lines as Packed init Packed{
                lines: packLines($words, $size, $state.width, $state.kit)
            };
            $state = tagOpen($state, "P");
            $state = placeInlineLines($state, $lines, $size);
            $state = tagClose($state);
        } elseif (hasBlockChild($c)) {
            # A description holding blocks lays them out in the indented column.
            $state = tagOpen($state, "Div");
            $state = renderBlocksIn($state, children($c), $indent, 0);
            $state = tagClose($state);
        } else {
            def savedX as int init $state.x;
            def savedW as int init $state.width;
            $state.x = $savedX + $indent;
            $state.width = $savedW - $indent;
            checkColumn($state.width);
            def words as list of IWord init inlineWords(children($c), $state.kit);
            def lines as Packed init Packed{
                lines: packLines($words, $size, $state.width, $state.kit)
            };
            $state = tagOpen($state, "P");
            $state = placeInlineLines($state, $lines, $size);
            $state = tagClose($state);
            $state.x = $savedX;
            $state.width = $savedW;
        }
    }
    return $state;
}

# expandTabs replaces a code line's tabs by spaces up to the next multiple of 4
# columns (Markdown's tab stop): a PDF font has no glyph for a tab.
func expandTabs(line as string) {
    if (not strings.contains($line, "\t")) {
        return $line;
    }
    def out as list of string init [];
    def col as int init 0;
    for (def part in strings.split($line, "\t")) {
        if (len($out) > 0) {
            def w as int init 4 - $col % 4;
            $out[] = strings.replicate(" ", $w);
            $col = $col + $w;
        }
        $out[] = $part;
        $col = $col + len($part);
    }
    return strings.join($out, "");
}

func renderCode(state as Layout, node as Node) {
    def raw as list of string init strings.split(text($node), "\n");
    # Fold each code line to the code column so a long line (a full command, a
    # URL) wraps onto the page instead of being clipped at the right margin.
    # Sanitize first so the fold measures exactly the glyphs that will be drawn.
    def colW as int init $state.width - 6;
    def mono as string init fontKey($state.kit, "mono");
    def size as int init $state.opts.bodySize;
    def lines as list of string init [];
    # The source line of each folded piece that lost a character (its first
    # piece reports it), else "".
    def lost as list of string init [];
    for (def l in $raw) {
        $l = expandTabs($l);
        def s as string init drawable($state.kit, $mono, $l);
        def report as string init "";
        if ($s != $l) {
            $report = $l;
        }
        for (def piece in foldK($state.kit, $mono, $size, $s, $colW)) {
            $lines[] = $piece;
            $lost[] = $report;
            $report = "";
        }
    }
    # Optional background fill / border behind the whole block (drawn before the
    # text). Both default to noFill(), so the default output is unchanged. The
    # block is kept together on one page so the panel frames all of it; one
    # taller than a page starts on a new page, and its panel ends with that page.
    def fill as Fill init $state.opts.codeFill;
    def border as Fill init $state.opts.codeBorder;
    if ($fill.on or $border.on) {
        def blockH as int init len($lines) * lineH($state.opts.bodySize) + 8;
        if (needsBreak($state, $blockH)) {
            $state = flushPage($state);
        }
        $state = landAnchors($state);
        $state = artifactBegin($state);
        def top as int init $state.y + 4;
        $blockH = math.min($blockH, usableHeight($state.opts) + 8);
        if ($fill.on) {
            $state.page = fillRect(
                $state.page,
                $state.x - 3,
                $top - $blockH,
                $state.width + 6,
                $blockH,
                $fill);
        }
        if ($border.on) {
            $state.page = strokeRect(
                $state.page,
                $state.x - 3,
                $top - $blockH,
                $state.width + 6,
                $blockH,
                $border);
        }
        $state = artifactEnd($state);
    }
    # Tagged: a code block is Code, a maths block a Formula whose alt text is
    # its TeX source.
    if ($node.kind == "math") {
        def f as pdf.StructElem init tagElem("Formula");
        $f.alt = text($node);
        $state = tagOpenElem($state, $f);
    } else {
        $state = tagOpen($state, "Code");
    }
    $state = placePlainLines($state, $lines, $mono, $size, 6, "mono", $lost);
    $state = tagClose($state);
    return $state;
}

func renderList(state as Layout, node as Node, depth as int) {
    def ordered as bool init attr($node, "ordered") == "true";
    def markerW as int init 18;
    def idx as int init smallIntAttr($node, "start", 1);
    def et as string init listEnumType($node);
    # Tagged: L, each item an LI of its marker (Lbl) and its content (LBody).
    def l as pdf.StructElem init tagElem("L");
    $l.attrs = {"ListNumbering": listNumbering($node)};
    $state = tagOpenElem($state, $l);
    for (def item in children($node)) {
        def marker as string init "-";
        def mw as int init $markerW;
        $state = pendIds($state, $item);
        $state = tagOpen($state, "LI");
        if ($ordered) {
            $marker = enumMarker($et, $idx) + ".";
            # A marker wider than the column ("100.", "xxxviii.") widens it so it
            # never runs into the text; every narrower one keeps the 18pt column.
            def need as int init roundPt(measureK(
                $state.kit,
                fontKey($state.kit, "body"),
                $state.opts.bodySize,
                drawable($state.kit, fontKey($state.kit, "body"), $marker))) + 2;
            if ($need > $mw) {
                $mw = $need;
            }
        }
        # GFM task list item: the checkbox stands in for the bullet; widen the
        # marker column so "[x]" fits.
        if (attr($item, "task") == "true") {
            $marker = "[ ]";
            if (attr($item, "checked") == "true") {
                $marker = "[x]";
            }
            $mw = 30;
        }
        if (needsBlockLayout($item)) {
            # An item holding blocks: the marker on the first line, the blocks
            # laid out in the column past it.
            if (needsBreak($state, lineH($state.opts.bodySize))) {
                $state = flushPage($state);
            }
            $state = tagOpen($state, "Lbl");
            $state = drawMarker($state, $marker);
            $state = tagClose($state);
            $state = tagOpen($state, "LBody");
            $state = renderBlocksIn($state, children($item), $mw, $depth);
            $state = tagClose($state);
            $state = tagClose($state);
            $idx = $idx + 1;
            continue;
        }
        # Separate the item's inline content from any nested sub-list.
        def inlineKids as list of Node init [];
        def nested as list of Node init [];
        for (def c in children($item)) {
            if (typeOf($c) == "list") {
                $nested[] = $c;
            } else {
                $inlineKids[] = $c;
            }
        }
        # Place the marker on the item's first line.
        if (needsBreak($state, lineH($state.opts.bodySize))) {
            $state = flushPage($state);
        }
        $state = tagOpen($state, "Lbl");
        $state = drawMarker($state, $marker);
        $state = tagClose($state);
        $state = tagOpen($state, "LBody");
        # Item text flows in a column indented past the marker, starting on that line.
        def savedX as int init $state.x;
        def savedW as int init $state.width;
        $state.x = $savedX + $mw;
        $state.width = $savedW - $mw;
        checkColumn($state.width);
        def words as list of IWord init inlineWords($inlineKids, $state.kit);
        def lines as Packed init Packed{
            lines: packLines($words, $state.opts.bodySize, $state.width, $state.kit)
        };
        if (len($lines.lines) == 0) {
            $state = landAnchors($state);
            $state.y = $state.y - lineH($state.opts.bodySize);
        } else {
            def bodySize as int init $state.opts.bodySize;
            $state = tagOpen($state, "P");
            $state = placeInlineLines($state, $lines, $bodySize);
            $state = tagClose($state);
        }
        for (def nl in $nested) {
            $state = renderList($state, $nl, $depth + 1);
        }
        $state = tagClose($state);
        $state = tagClose($state);
        $state.x = $savedX;
        $state.width = $savedW;
        $idx = $idx + 1;
    }
    $state = tagClose($state);
    return $state;
}

# drawMarker draws a list marker or a note label in the body font at the pen's
# first baseline (the pen does not move: the item's text follows on that line).
func drawMarker(state as Layout, marker as string) {
    $state = landAnchors($state);
    $state = markBegin($state);
    def body as string init fontKey($state.kit, "body");
    def size as int init $state.opts.bodySize;
    def baseline as int init $state.y - $size;
    def m as string init drawable($state.kit, $body, $marker);
    if ($m != $marker) {
        $state = noteLost($state, $body, "body", $marker, $baseline);
    }
    def ops as list of pdf.DrawOp init [];
    $ops = addTextOps($ops, $state.kit, $body, $state.x, $baseline, $size, $m);
    $state = drawOn($state, $ops);
    return $state;
}

# The wrapped lines of one table row plus the tallest cell's line count.
def struct RowCells {
    lines as list of list of string,
    maxLines as int
};

# cellLineH is the line advance inside a table cell - tighter than prose leading
# (1.2x) so a multi-line cell stays compact.
func cellLineH(size as int) {
    return ($size * 6) // 5;
}

# maxWordWidth is the width of the widest single (space-delimited) word in a string -
# the minimum a column must be so that word does not overflow its cell (wrapText
# cannot break inside a word).
func maxWordWidth(txt as string, kit as FontKit, font as string, size as int) {
    def m as int init 1;
    for (def w in strings.split($txt, " ")) {
        def ww as int init roundPt(measureK($kit, $font, $size, $w));
        if ($ww > $m) {
            $m = $ww;
        }
    }
    return $m;
}

# checkTableFits throws kind "limit" when `ncols` columns cannot each get
# MIN_PDF_CELL points of text (plus padding) in `avail` points: checked before
# any cell is measured, so a very wide table fails at once.
func checkTableFits(ncols as int, avail as int, pad as int) {
    def usable as int init 2 * $pad + MIN_PDF_CELL;
    if ($ncols * $usable > $avail) {
        throw Error{
            kind: "limit",
            message: "renderPdf: a table of {$ncols} columns is too wide for the page " +
                "(each column needs {$usable}pt, {$avail}pt available)"
        };
    }
}

# columnEdges sizes the columns to their content. Each column first claims a minimum
# (its widest word plus padding, so nothing overflows into the next column), then the
# remaining width is shared in proportion to the columns' natural (full-cell) widths -
# so a long "Description" gets the extra room without starving a short "Type". Returns
# ncols+1 cumulative x-offsets (0 .. avail), relative to the table's left.
func columnEdges(
    rows as list of Node,
    ncols as int,
    avail as int,
    kit as FontKit,
    font as string,
    size as int,
    pad as int) {
    checkTableFits($ncols, $avail, $pad);
    def nat as list of int init [];
    def mins as list of int init [];
    def c as int init 0;
    while ($c < $ncols) {
        $nat[] = 1;
        $mins[] = 1;
        $c = $c + 1;
    }
    for (def row in $rows) {
        def cells as list of Node init children($row);
        $c = 0;
        while ($c < $ncols) {
            if ($c < len($cells)) {
                def txt as string init drawable($kit, $font, plainText($cells[$c]));
                def w as int init roundPt(measureK($kit, $font, $size, $txt)) + 2 * $pad;
                if ($w > $nat[$c]) {
                    $nat[$c] = $w;
                }
                def mw as int init maxWordWidth($txt, $kit, $font, $size) + 2 * $pad;
                if ($mw > $mins[$c]) {
                    $mins[$c] = $mw;
                }
            }
            $c = $c + 1;
        }
    }
    def natTotal as int init 0;
    def minTotal as int init 0;
    $c = 0;
    while ($c < $ncols) {
        $natTotal = $natTotal + $nat[$c];
        $minTotal = $minTotal + $mins[$c];
        $c = $c + 1;
    }
    def usable as int init 2 * $pad + MIN_PDF_CELL;
    def extra as int init $avail - $minTotal;
    # When even the minimums exceed the page, every column keeps `usable` and the
    # rest is shared by how far each minimum exceeds it (best effort - a word
    # wider than its column then overflows its cell).
    def spare as int init $avail - $ncols * $usable;
    def excessTotal as int init 0;
    for (def m in $mins) {
        if ($m > $usable) {
            $excessTotal = $excessTotal + $m - $usable;
        }
    }
    def edges as list of int init [0];
    def x as int init 0;
    $c = 0;
    while ($c < $ncols) {
        def w as int init $mins[$c] + ($extra * $nat[$c]) // $natTotal;
        if ($extra < 0) {
            $w = $usable;
            if ($mins[$c] > $usable) {
                $w = $usable + ($spare * ($mins[$c] - $usable)) // $excessTotal;
            }
        }
        if ($c == $ncols - 1) {
            $w = $avail - $x;
        }
        $x = $x + $w;
        $edges[] = $x;
        $c = $c + 1;
    }
    return $edges;
}

# wrapRow word-wraps each cell of a row to its column (from `edges`), padding short
# rows to `ncols` empty cells, and reports the tallest cell so the row can be sized.
func wrapRow(
    cells as list of Node,
    ncols as int,
    edges as list of int,
    pad as int,
    kit as FontKit,
    font as string,
    size as int) {
    def lines as list of list of string init [];
    def maxLines as int init 1;
    def c as int init 0;
    while ($c < $ncols) {
        def txt as string init "";
        if ($c < len($cells)) {
            $txt = drawable($kit, $font, plainText($cells[$c]));
        }
        def colW as int init $edges[$c + 1] - $edges[$c];
        def wl as list of string init wrapK($kit, $font, $size, $txt, $colW - 2 * $pad);
        if (len($wl) == 0) {
            def one as list of string init [""];
            $wl = $one;
        }
        $lines[] = $wl;
        if (len($wl) > $maxLines) {
            $maxLines = len($wl);
        }
        $c = $c + 1;
    }
    return RowCells{lines: $lines, maxLines: $maxLines};
}

# cellX returns the x for one wrapped line within its column, honouring the cell's
# alignment ("right" / "center" / left).
func cellX(
    cellLeft as int,
    colW as int,
    pad as int,
    align as string,
    kit as FontKit,
    font as string,
    size as int,
    line as string) {
    if ($align == "right") {
        return $cellLeft + $colW - $pad - roundPt(measureK($kit, $font, $size, $line));
    }
    if ($align == "center") {
        return $cellLeft + ($colW - roundPt(measureK($kit, $font, $size, $line))) // 2;
    }
    return $cellLeft + $pad;
}

# renderTable draws a table as a ruled grid. The per-cell wrapping (`wrapRow`) and
# per-line x placement (`cellX`) are extracted as pure helpers that take no `Layout`,
# so the row loop mutates one `Layout` frame in place - no full-state copy per row.
func renderTable(state as Layout, node as Node) {
    # The table has as many columns as its widest grid row (spans counted, a
    # shorter row padded); whether they fit the page is checked before the grid
    # is built or a cell measured.
    def ncols as int init gridWidth($node);
    if ($ncols == 0) {
        return $state;
    }
    checkTableFits($ncols, $state.width, $state.opts.tablePad);
    # Spanning cells are laid out on a plain grid (a span keeps its text in its
    # first slot), since the columns below are fixed. The table is passed on
    # (borrowed), not copied into a local.
    if (hasSpans($node)) {
        $state = renderGrid($state, gridTable($node), $ncols);
        return $state;
    }
    $state = renderGrid($state, $node, $ncols);
    return $state;
}

# renderGrid lays out a span-free table of `ncols` columns (a shorter row is
# padded with empty cells). A row taller than a page is kind "limit": a row is
# never split across pages, so it would run off the bottom.
func renderGrid(state as Layout, t as Node, ncols as int) {
    def headRows as int init headerRowCount($t);
    def size as int init $state.opts.bodySize;
    def pad as int init $state.opts.tablePad;
    def lh as int init cellLineH($size);
    # Tagged: the grid slots a spanning cell covers, which are no cell.
    def tagged as bool init $state.opts.tagged;
    def covered as map of string to bool init {};
    if ($tagged) {
        $covered = coveredSlots($t);
    }
    def edges as list of int init columnEdges(
        $t.children,
        $ncols,
        $state.width,
        $state.kit,
        fontKey($state.kit, "body"),
        $size,
        $pad);
    def r as int init 0;
    for (def row in $t.children) {
        def role as string init "body";
        if ($r < $headRows) {
            $role = "bold";
        }
        def font as string init fontKey($state.kit, $role);
        def rc as RowCells init wrapRow(
            $row.children,
            $ncols,
            $edges,
            $pad,
            $state.kit,
            $font,
            $size);
        def rowH as int init $rc.maxLines * $lh + 2 * $pad;
        def pageH as int init usableHeight($state.opts);
        if ($rowH > $pageH) {
            throw Error{
                kind: "limit",
                message: "renderPdf: table row {$r + 1} is {$rowH}pt tall, more than " +
                    "a page holds ({$pageH}pt)"
            };
        }
        if (needsBreak($state, $rowH)) {
            $state = flushPage($state);
        }
        # The row's ids and those of its cells land at its top.
        $state = pendTree($state, $row);
        $state = landAnchors($state);
        def rowTop as int init $state.y;
        def rowBot as int init $state.y - $rowH;
        # Optional shaded background behind the header row (drawn first, then the cell
        # text and grid on top; colour reset to black).
        $state = tagOpen($state, "TR");
        if ($r < $headRows and $state.opts.tableHeaderFill.on) {
            def hf as Fill init $state.opts.tableHeaderFill;
            $state = artifactBegin($state);
            $state.page = fillRect($state.page, $state.x, $rowBot, $state.width, $rowH, $hf);
            $state = artifactEnd($state);
        }
        # Cell text, aligned per the column's markdown alignment, then the grid,
        # handed to `pdf` as one batch per row (tagged: one per cell, each cell
        # a TH or TD but a slot a span covers).
        def ops as list of pdf.DrawOp init [];
        def c as int init 0;
        while ($c < $ncols) {
            def cov as bool init $tagged and maps.has($covered, "{$r} {$c}");
            if ($tagged and not $cov) {
                $state = tagOpenElem($state, cellElem($row, $c, $r < $headRows));
                $state = markBegin($state);
            }
            def align as string init "left";
            if ($c < len($row.children)) {
                $align = attr($row.children[$c], "align");
                $state = noteLost(
                    $state,
                    $font,
                    $role,
                    plainText($row.children[$c]),
                    $rowTop - $pad - $size);
            }
            def cellLeft as int init $state.x + $edges[$c];
            def colW as int init $edges[$c + 1] - $edges[$c];
            def ly as int init $rowTop - $pad - $size;
            for (def ln in $rc.lines[$c]) {
                if ($cov) {
                    break;
                }
                def lx as int init cellX(
                    $cellLeft,
                    $colW,
                    $pad,
                    $align,
                    $state.kit,
                    $font,
                    $size,
                    $ln);
                $ops = addTextOps($ops, $state.kit, $font, $lx, $ly, $size, $ln);
                $ly = $ly - $lh;
            }
            if ($tagged and not $cov) {
                $state = drawOn($state, $ops);
                $ops = [];
                $state = tagClose($state);
            }
            $c = $c + 1;
        }
        # Grid: the top border once, a bottom border per row, and column verticals.
        def gridRight as int init $state.x + $state.width;
        if ($r == 0) {
            $ops[] = pdf.DrawOp.Line{
                fromX: $state.x,
                fromY: $rowTop,
                toX: $gridRight,
                toY: $rowTop
            };
        }
        $ops[] = pdf.DrawOp.Line{fromX: $state.x, fromY: $rowBot, toX: $gridRight, toY: $rowBot};
        def vc as int init 0;
        while ($vc <= $ncols) {
            def vx as int init $state.x + $edges[$vc];
            $ops[] = pdf.DrawOp.Line{fromX: $vx, fromY: $rowTop, toX: $vx, toY: $rowBot};
            $vc = $vc + 1;
        }
        $state = artifactBegin($state);
        $state = drawOn($state, $ops);
        $state = artifactEnd($state);
        $state = tagClose($state);
        $state.y = $rowBot;
        $r = $r + 1;
    }
    return $state;
}

# pdfAlertLabel is what this document calls an admonition kind: the author's own
# title first, then the caller's table, then the kind's name. The table is how a
# book in another language gets "Hinweis" without the module knowing any German.
func pdfAlertLabel(node as Node, opts as PdfOptions) {
    if ($node.title != "") {
        return $node.title;
    }
    if (maps.has($opts.admonitionLabels, $node.lang)) {
        return $opts.admonitionLabels[$node.lang];
    }
    return capitalise($node.lang);
}

# titled returns the admonition with its label prepended as a bold paragraph, so
# the quotation renderer can draw it without knowing what it is. Nodes are
# values, so this is a fresh one and the caller's tree is untouched.
func titled(node as Node, opts as PdfOptions) {
    def label as Node init nodeOf("strong");
    $label.children = [textNode(pdfAlertLabel($node, $opts))];
    def para as Node init nodeOf("paragraph");
    $para.children = [$label];
    def kids as list of Node init [$para];
    for (def child in $node.children) {
        $kids[] = $child;
    }
    def out as Node init $node;
    $out.children = $kids;
    return $out;
}

func renderQuote(state as Layout, node as Node, depth as int) {
    def indent as int init 16;
    def savedX as int init $state.x;
    def savedW as int init $state.width;
    def fill as Fill init $state.opts.quoteFill;
    def rule as Fill init $state.opts.quoteRule;
    def top as int init $state.y + 2;
    def startPage as int init $state.pageNo;
    # Tagged: renderBlock opened the quote's element, which ended any marked
    # content, so the background spliced in here sits outside all of it.
    def startLen as int init len($state.page.content);
    $state.x = $savedX + $indent;
    $state.width = $savedW - $indent;
    checkColumn($state.width);
    for (def child in children($node)) {
        $state = renderBlock($state, $child, $depth + 1);
    }
    $state.x = $savedX;
    $state.width = $savedW;
    # With a fill / rule configured, the background goes behind the text: PDF
    # paints in stream order, so its operators are spliced into the page's
    # content where the quote began, once the quote's height is known. Only a
    # quote that stayed on one page is painted; a page-spanning quote falls back
    # to no background (a single rectangle could not frame it).
    if (($fill.on or $rule.on) and $state.pageNo == $startPage) {
        def blockH as int init ($top - 2 - $state.y) + 4;
        def bg as pdf.Page init pdf.page($state.opts.pageWidth, $state.opts.pageHeight);
        if ($state.opts.tagged) {
            $bg = pdf.beginArtifact($bg);
        }
        if ($fill.on) {
            $bg = fillRect($bg, $savedX, $top - $blockH, $savedW, $blockH, $fill);
        }
        if ($rule.on) {
            $bg = fillRect($bg, $savedX, $top - $blockH, 3, $blockH, $rule);
        }
        if ($state.opts.tagged) {
            $bg = pdf.endTag($bg);
        }
        def c as string init $state.page.content;
        $state.page.content = $c[..$startLen] + $bg.content + $c[$startLen..];
    }
    return $state;
}

# renderBlock dispatches one block node and leaves a gap after it.
# renderRule draws a thematic break as a thin grey rule across the content column.
# fillRect paints a filled rectangle in (r, g, b) on a page and resets the colour
# to black, so text and later content stay black. strokeRect is the same for an
# outlined rectangle. Both operate on the page (not the whole layout, which would
# copy the finished-pages list), and fold the repeated colour / rect / reset
# triplet that every shaded box in the renderer used.
func fillRect(pg as pdf.Page, x as int, y as int, w as int, h as int, c as Fill) {
    def out as pdf.Page init pdf.color($pg, $c.r, $c.g, $c.b);
    $out = pdf.rect($out, $x, $y, $w, $h, true);
    return pdf.color($out, 0, 0, 0);
}

func strokeRect(pg as pdf.Page, x as int, y as int, w as int, h as int, c as Fill) {
    def out as pdf.Page init pdf.color($pg, $c.r, $c.g, $c.b);
    $out = pdf.rect($out, $x, $y, $w, $h, false);
    return pdf.color($out, 0, 0, 0);
}

func renderRule(state as Layout) {
    def h as int init lineH($state.opts.bodySize);
    if (needsBreak($state, $h)) {
        $state = flushPage($state);
    }
    $state = landAnchors($state);
    def midY as int init $state.y - $h // 2;
    $state = artifactBegin($state);
    $state.page = fillRect(
        $state.page,
        $state.x,
        $midY,
        $state.width,
        1,
        Fill{on: true, r: 128, g: 128, b: 128});
    $state = artifactEnd($state);
    $state.y = $state.y - $h;
    return $state;
}

# renderImage draws a supplied picture for a single-image paragraph, scaled to
# fit the text column and one page (aspect ratio kept). When no image was supplied
# for the node's URL - or the supplied one has no positive size - it falls back to
# the bracketed [alt] text, exactly as an inline image renders, so a missing image
# degrades to a caption rather than a blank.
func renderImage(state as Layout, node as Node) {
    if (not maps.has($state.placements, $node.url)) {
        $state = renderImageFallback($state, $node);
        return $state;
    }
    def img as pdf.Image init $state.placements[$node.url];
    if ($img.width <= 0 or $img.height <= 0) {
        $state = renderImageFallback($state, $node);
        return $state;
    }
    def w as int init pxToPoints($img.width, $state.opts.imageDpi);
    def h as int init pxToPoints($img.height, $state.opts.imageDpi);
    # Never wider than the text column (keep aspect ratio).
    if ($w > $state.width) {
        $w = $state.width;
        $h = atLeastOne($img.height * $w // $img.width);
    }
    # Never taller than a full page's usable height (keep aspect ratio), so an
    # over-tall picture fits one page instead of overflowing forever.
    def maxH as int init usableHeight($state.opts);
    if ($h > $maxH) {
        $h = $maxH;
        $w = atLeastOne($img.width * $h // $img.height);
    }
    # Break to a fresh page when it will not fit below the current position; a
    # freshly-started (empty) page just takes it, since it has been capped to fit.
    if (needsBreak($state, $h)) {
        $state = flushPage($state);
    }
    $state = pendIds($state, $node);
    $state = landAnchors($state);
    # Tagged: a Figure with the image's alt text, or an artifact when the image
    # is decorative.
    if (decorative($node)) {
        $state = artifactBegin($state);
    } else {
        def fig as pdf.StructElem init tagElem("Figure");
        $fig.alt = $node.text;
        $state = tagOpenElem($state, $fig);
        $state = markBegin($state);
    }
    # drawImage places by the lower-left corner; $state.y is the current top.
    $state.page = pdf.drawImage($state.page, $img, $state.x, $state.y - $h, $w, $h);
    if (decorative($node)) {
        $state = artifactEnd($state);
    } else {
        $state = tagClose($state);
    }
    $state.y = $state.y - $h;
    return $state;
}

# renderImageFallback renders a bare image node as a one-line paragraph, so a URL
# with no supplied bytes keeps the [alt] text (the same run inlineText produces).
func renderImageFallback(state as Layout, node as Node) {
    def para as Node init nodeOf("paragraph");
    $para.children = [$node];
    $state = renderParagraph($state, $para);
    return $state;
}

# renderBlocksIn lays out mixed content (inline runs become paragraphs) in a
# column indented `indent` points, as a list item, a description or a footnote
# holds it. The container leaves its own gap after it, so the last inner block's
# gap is taken back.
func renderBlocksIn(state as Layout, ns as list of Node, indent as int, depth as int) {
    def savedX as int init $state.x;
    def savedW as int init $state.width;
    $state.x = $savedX + $indent;
    $state.width = $savedW - $indent;
    checkColumn($state.width);
    def gapped as bool init false;
    for (def b in blockify($ns)) {
        $state = renderBlock($state, $b, $depth + 1);
        $gapped = typeOf($b) != "page_break";
    }
    if ($gapped) {
        $state.y = $state.y + blockGap($state.opts);
    }
    $state.x = $savedX;
    $state.width = $savedW;
    return $state;
}

# wrapAll returns a paragraph whose inline children all sit inside one `kind`
# node (strong / emphasis), so the whole run draws in that node's font.
func wrapAll(ns as list of Node, kind as string) {
    def inner as Node init nodeOf($kind);
    $inner.children = $ns;
    def para as Node init nodeOf("paragraph");
    $para.children = [$inner];
    return $para;
}

# renderLineBlock draws a line block one line to a row, no gap between lines; an
# empty line keeps its height and a nested line block is indented.
func renderLineBlock(state as Layout, node as Node) {
    for (def c in children($node)) {
        if (typeOf($c) == "line_block") {
            $state = pendIds($state, $c);
            $state = tagOpen($state, "Div");
            def savedX as int init $state.x;
            def savedW as int init $state.width;
            $state.x = $savedX + 18;
            $state.width = $savedW - 18;
            checkColumn($state.width);
            $state = renderLineBlock($state, $c);
            $state = tagClose($state);
            $state.x = $savedX;
            $state.width = $savedW;
        } elseif (len(children($c)) == 0) {
            if (needsBreak($state, lineH($state.opts.bodySize))) {
                $state = flushPage($state);
            }
            $state = pendIds($state, $c);
            $state = landAnchors($state);
            $state.y = $state.y - lineH($state.opts.bodySize);
        } else {
            $state = pendIds($state, $c);
            def para as Node init nodeOf("paragraph");
            $para.children = children($c);
            $state = renderParagraph($state, $para);
        }
    }
    return $state;
}

# renderNote draws a footnote or citation: its bracketed label hanging in the
# margin of the first line, the note's content in the column past it. A note
# with a `backref` makes its label a link back to that reference.
func renderNote(state as Layout, node as Node, depth as int) {
    def raw as string init noteLabel($node);
    def body as string init fontKey($state.kit, "body");
    def size as int init $state.opts.bodySize;
    def labelW as int init roundPt(measureK(
        $state.kit,
        $body,
        $size,
        drawable($state.kit, $body, $raw)));
    def lw as int init $labelW + 6;
    if ($lw < 24) {
        $lw = 24;
    }
    if (needsBreak($state, lineH($state.opts.bodySize))) {
        $state = flushPage($state);
    }
    # Tagged: a Note (with an ID, as PDF/UA asks) whose label is its Lbl, a
    # Link when it leads back.
    def note as pdf.StructElem init tagElem("Note");
    $note.id = "note" + convert.toString(nextElem($state));
    $state = tagOpenElem($state, $note);
    $state = tagOpen($state, "Lbl");
    def back as string init attr($node, "backref");
    def linkElem as int init nextElem($state);
    if ($back != "") {
        def le as pdf.StructElem init tagElem("Link");
        $le.alt = $raw;
        $state = tagOpenElem($state, $le);
    }
    $state = drawMarker($state, $raw);
    if ($back != "") {
        def baseline as int init $state.y - $size;
        def lbl as IWord;
        $lbl.dest = $back;
        def kid as pdf.StructKid init annotKid($state, $linkElem);
        $state = drawOn($state, [linkOp($lbl, $state.x, $state.x + $labelW, $baseline, $size)]);
        if ($state.opts.tagged) {
            $state.kids[] = $kid;
        }
        $state = tagClose($state);
    }
    $state = tagClose($state);
    if (len(children($node)) == 0) {
        $state.y = $state.y - lineH($state.opts.bodySize);
        $state = tagClose($state);
        return $state;
    }
    $state = renderBlocksIn($state, children($node), $lw, $depth);
    $state = tagClose($state);
    return $state;
}

# renderFigure draws a figure: the picture (or its [alt] text), the caption in
# italics, then the legend. A figure's `number` opens its first caption
# ("Figure 3: ..."), or is a caption line of its own after the figure.
func renderFigure(state as Layout, node as Node, depth as int) {
    def label as string init captionLabel($node, hasCaption($node));
    for (def c in children($node)) {
        match (typeOf($c)) {
            when "image" { $state = renderImage($state, $c); }
            when "caption" {
                $state.y = $state.y - blockGap($state.opts) // 2;
                $state = pendIds($state, $c);
                $state = tagOpen($state, "Caption");
                $state = renderParagraph(
                    $state,
                    wrapAll(numberedInline($label, children($c)), "emphasis"));
                $state = tagClose($state);
                $label = "";
            }
            when "legend" {
                $state.y = $state.y - blockGap($state.opts) // 2;
                $state = pendIds($state, $c);
                $state = tagOpen($state, "Div");
                $state = renderBlocksIn($state, children($c), 0, $depth);
                $state = tagClose($state);
            }
            else {
                if (isBlockKind(typeOf($c))) {
                    $state = renderBlock($state, $c, $depth + 1);
                } else {
                    def para as Node init nodeOf("paragraph");
                    $para.children = [$c];
                    $state = renderParagraph($state, $para);
                }
            }
        }
    }
    if ($label != "") {
        $state.y = $state.y - blockGap($state.opts) // 2;
        $state = tagOpen($state, "Caption");
        $state = renderParagraph($state, wrapAll([textNode($label)], "emphasis"));
        $state = tagClose($state);
    }
    return $state;
}

func renderBlock(state as Layout, node as Node, depth as int) {
    # The block's id lands with the first line it places.
    $state = pendIds($state, $node);
    # Tagged: the element of a block whose renderer opens none of its own.
    def tag as string init blockTag($node.kind);
    if ($tag != "" and $state.opts.tagged) {
        $state = tagOpen($state, $tag);
        $state = renderBlockKind($state, $node, $depth);
        $state = tagClose($state);
        return $state;
    }
    $state = renderBlockKind($state, $node, $depth);
    return $state;
}

# renderBlockKind dispatches one block node and leaves a gap after it.
func renderBlockKind(state as Layout, node as Node, depth as int) {
    match (typeOf($node)) {
        when "heading" { $state = renderHeading($state, $node); }
        when "paragraph" {
            # A paragraph that is a single image on its own line becomes a drawn
            # picture (when the caller supplied bytes for its URL); every other
            # paragraph - including one with an image mid-sentence - flows as text,
            # so an inline image keeps its [alt] run.
            def kids as list of Node init children($node);
            if (len($kids) == 1 and typeOf($kids[0]) == "image") {
                $state = renderImage($state, $kids[0]);
            } else {
                $state = renderParagraph($state, $node);
            }
        }
        when "list" { $state = renderList($state, $node, $depth); }
        when "definition_list" { $state = renderDefList($state, $node); }
        when "code", "math" { $state = renderCode($state, $node); }
        when "toc" {
            # Its list was built by resolveGenerated, of links to the
            # headings' destinations.
            if ($node.title == "" and len(children($node)) == 0) {
                return $state;
            }
            if ($node.title != "") {
                $state = renderParagraph($state, wrapAll([textNode($node.title)], "strong"));
            }
            for (def c in children($node)) {
                $state = renderList($state, $c, $depth);
            }
        }
        when "table" {
            # A table's `title` is a bold line above it, after its `number`
            # ("Table 2: ...", or the label alone).
            def title as string init numberedText(
                captionLabel($node, $node.title != ""),
                $node.title);
            if ($title != "") {
                $state = tagOpen($state, "Caption");
                $state = renderParagraph($state, wrapAll([textNode($title)], "strong"));
                $state = tagClose($state);
            }
            $state = renderTable($state, $node);
        }
        when "quote" { $state = renderQuote($state, $node, $depth); }
        # An admonition is a quotation with a title, and print has had that
        # shape for centuries. Giving the label to `renderQuote` as an ordinary
        # first child means it is measured with the rest, so the panel covers it
        # and a page-spanning callout falls back the same way a quotation does.
        when "admonition" {
            def panel as Node init titled($node, $state.opts);
            $state = renderQuote($state, $panel, $depth);
        }
        when "thematic_break" { $state = renderRule($state); }
        when "line_block" { $state = renderLineBlock($state, $node); }
        when "footnote", "citation" { $state = renderNote($state, $node, $depth); }
        when "figure" { $state = renderFigure($state, $node, $depth); }
        # A topic is drawn like an admonition: a titled quotation.
        when "topic" {
            def t as Node init $node;
            if ($node.title != "") {
                $t = titled($node, $state.opts);
            }
            $state = renderQuote($state, $t, $depth);
        }
        when "rubric" { $state = renderParagraph($state, wrapAll(children($node), "strong")); }
        when "container" {
            $state = renderBlocksIn($state, children($node), 0, $depth);
            # renderBlocksIn took back the inner gap; the container's own follows.
        }
        when "page_break" {
            # Start a fresh page; no trailing gap.
            $state = flushPage($state);
            return $state;
        }
        else { return $state; }
    }
    $state.y = $state.y - blockGap($state.opts);
    return $state;
}

# --- entry points ---------------------------------------------------

# What layoutBlocks hands back: every page (the last one included), bookmark,
# report entry and destination of the layout.
def struct LaidOut {
    pages as list of pdf.Page,
    bks as list of pdf.OutlineEntry,
    missing as list of MissingGlyph,
    dests as list of pdf.NamedDest,
    tags as TagTree
};

# layoutBlocks lays out the top-level blocks. Every finalised page, bookmark and
# report entry is collected into local lists, handed to `pdf` once at the end:
# each call into `pdf` that takes the document rebuilds all of it (pages,
# outline, images) on the way in and out, so a call per page or per bookmark
# would be O(n^2) over a long book. The page NUMBER a bookmark references is
# independent of when the page is attached.
func layoutBlocks(state as Layout, blocks as list of Node) as LaidOut {
    if (blocksHaveGenerated($blocks)) {
        return layoutNodes($state, resolveGenerated($blocks, true));
    }
    return layoutNodes($state, $blocks);
}

# layoutNodes is layoutBlocks for blocks whose `toc` and `ref` nodes are
# resolved.
func layoutNodes(state as Layout, blocks as list of Node) as LaidOut {
    def allPages as list of pdf.Page init [];
    def bks as list of pdf.OutlineEntry init [];
    def missing as list of MissingGlyph init [];
    def dests as list of pdf.NamedDest init [];
    def tags as TagTree init TagTree{elems: [], kids: []};
    for (def block in $blocks) {
        $state = renderBlock($state, $block, 0);
        for (def d in $state.dests) {
            $dests[] = $d;
        }
        $state.dests = [];
        for (def e in $state.elems) {
            $tags.elems[] = $e;
        }
        for (def k in $state.kids) {
            $tags.kids[] = $k;
        }
        $state.elemBase = $state.elemBase + len($state.elems);
        $state.elems = [];
        $state.kids = [];
        for (def p in $state.done) {
            $allPages[] = $p;
        }
        $state.done = [];
        for (def b in $state.bks) {
            $bks[] = $b;
        }
        $state.bks = [];
        for (def m in $state.missing) {
            $missing[] = $m;
        }
        $state.missing = [];
    }
    # Ids after the last line placed land where the layout ended.
    $state = landAnchors($state);
    for (def d in $state.dests) {
        $dests[] = $d;
    }
    $state = markEnd($state);
    for (def e in $state.elems) {
        $tags.elems[] = $e;
    }
    for (def k in $state.kids) {
        $tags.kids[] = $k;
    }
    $allPages[] = $state.page;
    return LaidOut{pages: $allPages, bks: $bks, missing: $missing, dests: $dests, tags: $tags};
}

/**
 * Lay a parsed (or hand-built / transformed) `markdown` document tree out to a
 * `pdf.Document` and report what could not be drawn. `doc` is the document,
 * ready for any document-level work (a running header or footer with
 * `pdf.setHeader` / `pdf.setFooter`, extra `pdf.info` metadata) before
 * `pdf.render`; `missing` lists every character no font of its role has (drawn
 * as `unencodable` instead), with its page and baseline, so a caller can warn or
 * refuse the document. `renderPdfDoc` and `renderPdf` lay out the same way and
 * drop the list.
 *
 * A `document` lays out its children; any other root is laid out as the one
 * block it is, as `render` does. The Info dictionary takes the `PdfOptions`
 * metadata; each of `title`, `author`, `subject` and `keywords` left empty
 * comes from the document's `meta` (the title, the authors and keywords
 * joined with ", ", the subtitle).
 *
 * Links are clickable: a URL `html.safeUrl` passes is a URI annotation over
 * every line of its text, a `#id` (a link, a `ref`, a note reference, a
 * note's back link, a `toc` entry) a GoTo to the named destination every
 * node with an `id` becomes; one whose id is on no node placed is plain text,
 * listed in `unresolved`. With `tagged` the document is tagged PDF claiming
 * PDF/UA-1 (a structure tree, marked content, alt text, the language); with
 * `pdfa` "2b" it claims PDF/A-2b. Both embed every font.
 *
 * Every crossing into `pdf` that carries the document happens once per render:
 * the bookmarks, the embedded faces a page drew from, the images and the pages
 * are each handed over as one list at the end.
 * @param doc {Node} the document root node from `parse` (or any block)
 * @param opts? {PdfOptions} the page geometry and fonts (`PdfOptions{}` when
 *   left out)
 * @return {PdfResult} the laid-out document and the characters it could not draw
 * @throws {Error} kind "doctree": a `bodySize` or `imageDpi` under 1, a negative
 *   `margin` or `tablePad`, a page whose area inside the margins is under 72pt in width or
 *   height or lower than one body line, two images or two different faces
 *   under one resource name, a face without a name or named like a standard-14
 *   font, a heading whose level is not 1-6, a `toc` or `ref` as `render`
 *   refuses it, an `onLoss` other than "drop" or "refuse", a loss under
 *   "refuse" (the first, by its JSON Pointer), a `pdfa` other than "" or
 *   "2b"; with `tagged`: an image without alt text that is not decorative, a
 *   decorative one with alt text, a `decorative` other than "true" or
 *   "false", a first heading not of level 1, a skipped heading level, no
 *   title, no `meta.lang` (by their JSON Pointer); with `tagged` or `pdfa`:
 *   text drawn in a standard-14 font
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000, nesting that leaves the text column under 72pt, a table too wide
 *   for the page, a table row taller than a page, a table whose grid needs
 *   more than 50,000 empty cells
 */
export func layoutPdf(doc as Node, opts? as PdfOptions) as PdfResult {
    checkPdfOptions($opts);
    checkRender($doc, 1, MAX_JSON_NODES);
    applyOnLoss("renderPdf", $opts.onLoss, $doc, PDF_CAPS);
    checkTagged($doc, $opts);
    # A light placement lookup (each image with its byte fields stripped) is
    # threaded through the layout: `drawImage` needs only the resource name, and
    # copying image bytes on every per-block Layout copy would be O(blocks *
    # image bytes). Iteration is in the images map's insertion order (a language
    # guarantee), so registration - and thus the resource numbering `render`
    # assigns - is deterministic regardless of how the caller built the map.
    def imgs as list of pdf.Image init [];
    def placements as map of string to pdf.Image init {};
    def seenNames as map of string to bool init {};
    def emptyBytes as bytes;
    for (def url in $opts.images) {
        def img as pdf.Image init $opts.images[$url];
        if (maps.has($seenNames, $img.name)) {
            treeFail("doctree: PdfOptions.images has two images named '" + $img.name +
                "'; each image needs a unique resource name (from pdf.loadImage)");
        }
        $seenNames[$img.name] = true;
        $imgs[] = $img;
        def light as pdf.Image init $img;
        $light.data = $emptyBytes;
        $light.smask = $emptyBytes;
        $light.hasSmask = false;
        $placements[$url] = $light;
    }
    def setup as FaceSetup init setupFaces($opts);

    # Thread the placement lookup and the face metrics, not the byte-heavy images
    # map and font files, through layout.
    def slim as PdfOptions init $opts;
    def noFace as pdf.LoadedFont;
    def noFaces as list of pdf.LoadedFont init [];
    $slim.images = {};
    $slim.bodyFace = $noFace;
    $slim.boldFace = $noFace;
    $slim.italicFace = $noFace;
    $slim.monoFace = $noFace;
    $slim.headingFace = $noFace;
    $slim.bodyFallbacks = $noFaces;
    $slim.boldFallbacks = $noFaces;
    $slim.italicFallbacks = $noFaces;
    $slim.monoFallbacks = $noFaces;
    $slim.headingFallbacks = $noFaces;
    def state as Layout init newLayout($slim);
    $state.placements = $placements;
    if (len($setup.faces) > 0) {
        $state.kit = buildKit($slim, $setup, $doc);
    }
    # Tagged: the structure tree's root.
    $state = tagOpen($state, "Document");
    # A document lays out its children; any other root is laid out as the one
    # block it is, as `render` does.
    def out as LaidOut;
    if ($doc.kind == "document") {
        $out = layoutBlocks($state, $doc.children);
    } else {
        $out = layoutBlocks($state, [rootBlock($doc)]);
    }
    # The first destination of each name is the target; a GoTo to a name
    # that never landed is taken off its page and reported.
    def ds as DestSet init uniqueDests($out.dests);
    def pruned as Pruned init pruneLinks($out.pages, $ds.names);
    def allPages as list of pdf.Page init $pruned.pages;
    checkEmbedded($allPages, $opts);
    def bks as list of pdf.OutlineEntry init $out.bks;
    def missing as list of MissingGlyph init $out.missing;
    # The slim options: withMeta copies them, and buildDoc reads only the Info.
    def outdoc as pdf.Document init buildDoc(withMeta($slim, $doc.meta));
    if (len($bks) > 0) {
        $outdoc = pdf.bookmarks($outdoc, $bks);
    }
    if (len($setup.faces) > 0) {
        def used as list of pdf.LoadedFont init usedFaces($setup.faces, $allPages);
        if (len($used) > 0) {
            $outdoc = pdf.addFonts($outdoc, $used);
        }
    }
    if (len($imgs) > 0) {
        $outdoc = pdf.addImages($outdoc, $imgs);
    }
    $outdoc = pdf.addPages($outdoc, $allPages);
    if (len($ds.dests) > 0) {
        $outdoc = pdf.destinations($outdoc, $ds.dests);
    }
    if ($opts.tagged) {
        def tags as TagTree init prunedTags($out.tags, $pruned.moved);
        $outdoc = pdf.structure($outdoc, $tags.elems, $tags.kids);
        $outdoc = pdf.setLang($outdoc, $doc.meta.lang);
    }
    $outdoc = pdf.conformance($outdoc, $opts.tagged, $opts.pdfa);
    return PdfResult{doc: $outdoc, missing: $missing, unresolved: unresolvedLinks($doc, $ds.names)};
}

/**
 * Lay a parsed (or hand-built / transformed) `markdown` document tree out to a
 * `pdf.Document`, ready for any document-level work - a running header or footer
 * (`pdf.setHeader` / `pdf.setFooter`, with `%page%` / `%pages%`), extra `pdf.info`
 * metadata, more bookmarks - before it is serialised with `pdf.render`. This is
 * the seam `renderPdf` renders through; use it directly when you need the document
 * itself (a page number in a book's footer needs the total page count, which only
 * exists once the whole document is laid out). `layoutPdf` is the same with the
 * list of characters that could not be drawn.
 * @param doc {Node} the document root node from `parse` (or any block)
 * @param opts? {PdfOptions} the page geometry and fonts (`PdfOptions{}` when
 *   left out)
 * @return {pdf.Document} the laid-out document, not yet serialised
 * @throws {Error} kind "doctree" or "limit": as `layoutPdf`
 */
export func renderPdfDoc(doc as Node, opts? as PdfOptions) as pdf.Document {
    def res as PdfResult init layoutPdf($doc, $opts);
    return $res.doc;
}

/**
 * Render a parsed (or hand-built / transformed) `markdown` document tree to PDF bytes
 * with the given options. A one-liner over `renderPdfDoc` + `pdf.render`; call those
 * two directly when you need to touch the `pdf.Document` in between.
 * @param doc {Node} the document root node from `parse` (or any block)
 * @param opts? {PdfOptions} the page geometry and fonts (`PdfOptions{}` when
 *   left out)
 * @return {bytes} the PDF document
 * @throws {Error} kind "doctree" or "limit": as `layoutPdf`
 */
export func renderPdf(doc as Node, opts? as PdfOptions) as bytes {
    return pdf.render(renderPdfDoc($doc, $opts));
}

