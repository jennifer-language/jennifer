# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0
#
# doctree_html.inc.j - the HTML reader. Included (textual splice) into
# doctree.j; it declares no `use` of its own and relies on the includer's
# imports (html, strings, regex, maps, lists, convert) and helpers (Node, Meta,
# nodeOf, textNode, treeFail, plainTextNode, mdAttrSafe, ATTR_ALIGNS,
# KIND_CLASS, MAX_JSON_DEPTH, MAX_JSON_NODES, checkTree, JSON_VERSION,
# GenIndex, indexInto, capitalise, normalize). Private to the doctree module
# but for `fromHtml` and `HtmlReadOptions`.
#
# The reader is the inverse of renderHtml: every element the renderer writes
# (a footnote's <aside>, an admonition's <div>, the contents <nav>, a maths
# <div class="math">, ...) reads back as the node it came from, so rendering a
# read tree writes the same HTML. Other HTML maps onto the nearest kind.
# Doctree lives on the reading side because its renderer imports html: html
# importing doctree would be an import cycle.

/**
 * Options for `fromHtml`. The zero value reads leniently: an element the
 * reader does not know is unwrapped (its content kept), and a block element in
 * inline content (a `<div>` in a `<p>` or a link) gives its inline content.
 * @field strict {bool} refuse an unknown element, an element out of its place
 *   (an `<li>` outside a list, a `<td>` outside a row) and a block element in
 *   inline content, with kind "doctree", instead of unwrapping it
 */
export def struct HtmlReadOptions {
    strict as bool
};

# The most text fromHtml reads: text nodes and attribute values, in characters.
# Kind "limit" past it.
def const FH_MAX_TEXT as int init 4194304;

# What the reader is doing: the caller's strictness, and whether the content
# being read is inline (a paragraph's, a heading's, a link's).
def struct FhCtx {
    strict as bool,
    inline as bool
};

# The size of an html tree as fromHtml counts it before reading.
def struct FhSize {
    nodes as int,
    text as int
};

# Elements left out with their content: scripts, styles, forms and their
# controls, embedded and foreign content, the document head.
def const FH_DROP as map of string to bool init {
    "script": true,
    "style": true,
    "template": true,
    "noscript": true,
    "iframe": true,
    "object": true,
    "embed": true,
    "param": true,
    "frame": true,
    "frameset": true,
    "canvas": true,
    "svg": true,
    "math": true,
    "audio": true,
    "video": true,
    "source": true,
    "track": true,
    "map": true,
    "area": true,
    "head": true,
    "title": true,
    "meta": true,
    "link": true,
    "base": true,
    "input": true,
    "button": true,
    "select": true,
    "textarea": true,
    "option": true,
    "optgroup": true,
    "datalist": true,
    "output": true,
    "label": true,
    "fieldset": true,
    "legend": true,
    "progress": true,
    "meter": true,
    "dialog": true,
    "wbr": true
};

# Elements whose content is read in their place: the tree has nothing for the
# element itself. `#root` is the node html.parse returns.
def const FH_UNWRAP as map of string to bool init {
    "#root": true,
    "html": true,
    "body": true,
    "form": true,
    "picture": true
};

# The inline elements that map onto one kind each.
def const FH_INLINE as map of string to string init {
    "em": "emphasis",
    "i": "emphasis",
    "strong": "strong",
    "b": "strong",
    "s": "strikethrough",
    "del": "strikethrough",
    "strike": "strikethrough",
    "mark": "highlight",
    "sub": "subscript",
    "sup": "superscript",
    "u": "underline",
    "cite": "cite"
};

# The sectioning elements, each a `container` (as a <div> without a class the
# reader knows).
def const FH_SECTION as map of string to bool init {
    "div": true,
    "section": true,
    "article": true,
    "main": true,
    "header": true,
    "footer": true,
    "address": true,
    "aside": true,
    "nav": true
};

# The block elements the reader maps (the sectioning ones aside).
def const FH_BLOCK as map of string to bool init {
    "h1": true,
    "h2": true,
    "h3": true,
    "h4": true,
    "h5": true,
    "h6": true,
    "p": true,
    "ul": true,
    "ol": true,
    "menu": true,
    "dl": true,
    "table": true,
    "blockquote": true,
    "pre": true,
    "figure": true,
    "hr": true
};

# Elements that belong inside one parent element, read there.
def const FH_PLACED as map of string to bool init {
    "li": true,
    "dt": true,
    "dd": true,
    "tr": true,
    "td": true,
    "th": true,
    "thead": true,
    "tbody": true,
    "tfoot": true,
    "caption": true,
    "colgroup": true,
    "col": true,
    "figcaption": true
};

# Elements the reader does not know that a browser sets on their own lines.
def const FH_OWN_LINE as map of string to bool init {
    "details": true,
    "hgroup": true,
    "summary": true
};

# HTML whitespace (a text of nothing else is not content between blocks).
def const FH_SPACE as string init '^[ \t\n\r\f]*$';
# The same characters, to trim.
def const FH_BLANKS as string init " \t\n\r\u000C";

# fhFail throws the reader's kind "doctree" error.
func fhFail(msg as string) {
    treeFail("doctree: fromHtml: " + $msg);
}

# fhLimit throws the reader's kind "limit" error.
func fhLimit(msg as string) {
    throw Error{kind: "limit", message: "doctree: fromHtml: " + $msg};
}

# fhMeasure counts the nodes and the text of the tree under `n` (at `depth`,
# the root is 1) that fromHtml reads, leaving out what it drops, and throws
# kind "limit" past the caps. The tree it builds is at most one node deeper
# than what it reads (an inline run wrapped in a paragraph), so it stays
# inside MAX_JSON_DEPTH.
func fhMeasure(n as html.Node, depth as int, size as FhSize) as FhSize {
    if ($depth >= MAX_JSON_DEPTH) {
        fhLimit("HTML nests deeper than {MAX_JSON_DEPTH} levels");
    }
    $size.nodes = $size.nodes + 1;
    if ($size.nodes > MAX_JSON_NODES) {
        fhLimit("HTML has more than {MAX_JSON_NODES} nodes");
    }
    if ($n.kind == html.NodeKind.Text) {
        $size.text = $size.text + len($n.text);
    } elseif ($n.kind == html.NodeKind.Element and not maps.has(FH_DROP, strings.lower($n.tag))) {
        for (def a in $n.attrs) {
            $size.text = $size.text + len($a.value);
        }
        for (def c in $n.children) {
            $size = fhMeasure($c, $depth + 1, $size);
        }
    }
    if ($size.text > FH_MAX_TEXT) {
        fhLimit("HTML has more than {FH_MAX_TEXT} characters of text");
    }
    return $size;
}

# fhTag is an element's tag name in lower case, as HTML matches it.
func fhTag(n as html.Node) as string {
    if ($n.kind != html.NodeKind.Element) {
        return "";
    }
    return strings.lower($n.tag);
}

# fhAttr is an element's attribute `name` ("" when it has none); of two with
# one name the first counts, as in HTML.
func fhAttr(n as html.Node, name as string) as string {
    for (def a in $n.attrs) {
        if (strings.lower($a.name) == $name) {
            return $a.value;
        }
    }
    return "";
}

# fhHasAttr reports whether an element has the attribute `name`.
func fhHasAttr(n as html.Node, name as string) as bool {
    for (def a in $n.attrs) {
        if (strings.lower($a.name) == $name) {
            return true;
        }
    }
    return false;
}

# fhTokens splits a class attribute into its names.
func fhTokens(cls as string) as list of string {
    def t as string init strings.trimSet($cls, FH_BLANKS);
    if ($t == "") {
        return [];
    }
    return regex.split('[ \t\n\r\f]+', $t);
}

# fhFirstClass is an element's first class name ("" for none).
func fhFirstClass(n as html.Node) as string {
    def tokens as list of string init fhTokens(fhAttr($n, "class"));
    if (len($tokens) == 0) {
        return "";
    }
    return $tokens[0];
}

# fhClassRest is a class attribute without the names `consumed` (the first of
# each), the rest joined by a space; `cls` itself when nothing is consumed.
func fhClassRest(cls as string, consumed as list of string) as string {
    if (len($consumed) == 0) {
        return $cls;
    }
    def left as list of string init $consumed;
    def kept as list of string init [];
    for (def t in fhTokens($cls)) {
        def at as int init lists.indexOf($left, $t);
        if ($at >= 0) {
            $left[$at] = "";
        } else {
            $kept[] = $t;
        }
    }
    return strings.join($kept, " ");
}

# fhAttrs is an element's attributes a node keeps: the names the HTML renderer
# writes (mdAttrSafe: `id`, `class`, `lang`, `title`, `data-*`, ...) in lower
# case, but `skip`, which the caller reads into fields, and an `align` the
# renderer would drop. A class loses the names `consumed` that made the element
# the kind it is read as (`math`, `footnote`, ...) and goes when none are left.
func fhAttrs(
    n as html.Node,
    skip as list of string,
    consumed as list of string) as map of string to string {
    def out as map of string to string init {};
    def seen as map of string to bool init {};
    for (def a in $n.attrs) {
        def name as string init strings.lower($a.name);
        if (maps.has($seen, $name)) {
            continue;
        }
        $seen[$name] = true;
        if (lists.contains($skip, $name) or not mdAttrSafe($name)) {
            continue;
        }
        def v as string init $a.value;
        if ($name == "align" and not maps.has(ATTR_ALIGNS, $v)) {
            continue;
        }
        if ($name == "class") {
            $v = fhClassRest($v, $consumed);
            if ($v == "") {
                continue;
            }
        }
        $out[$name] = $v;
    }
    return $out;
}

# fhPlain is the text of the content under `n` as a string: its text nodes
# joined, a <br> a newline, what fromHtml drops left out.
func fhPlain(n as html.Node) as string {
    if ($n.kind == html.NodeKind.Text) {
        return $n.text;
    }
    def tag as string init fhTag($n);
    if ($tag == "br") {
        return "\n";
    }
    if ($tag == "" or maps.has(FH_DROP, $tag)) {
        return "";
    }
    def parts as list of string init [];
    for (def c in $n.children) {
        $parts[] = fhPlain($c);
    }
    return strings.join($parts, "");
}

# fhWhite reports whether a node is a text of HTML whitespace alone.
func fhWhite(n as Node) as bool {
    return plainTextNode($n) and regex.matches(FH_SPACE, $n.text);
}

# fhWhiteHtml reports whether an html node is a text of whitespace alone.
func fhWhiteHtml(n as html.Node) as bool {
    return $n.kind == html.NodeKind.Text and regex.matches(FH_SPACE, $n.text);
}

# fhInlineKind reports whether a node is inline.
func fhInlineKind(n as Node) as bool {
    return KIND_CLASS[$n.kind] == "inline";
}

# fhBlocks shapes read nodes for a node that holds blocks only: each run of
# inline nodes becomes a paragraph, a run of whitespace alone is dropped.
func fhBlocks(ns as list of Node) as list of Node {
    def out as list of Node init [];
    def run as list of Node init [];
    def content as bool init false;
    for (def c in $ns) {
        if (fhInlineKind($c)) {
            $run[] = $c;
            if (not fhWhite($c)) {
                $content = true;
            }
            continue;
        }
        if ($content) {
            def p as Node init nodeOf("paragraph");
            $p.children = $run;
            $out[] = $p;
        }
        $run = [];
        $content = false;
        $out[] = $c;
    }
    if ($content) {
        def p as Node init nodeOf("paragraph");
        $p.children = $run;
        $out[] = $p;
    }
    return $out;
}

# fhFlow shapes read nodes for a node that holds blocks and inline nodes:
# next to a block, whitespace alone is not content.
func fhFlow(ns as list of Node) as list of Node {
    def mixed as bool init false;
    for (def c in $ns) {
        if (not fhInlineKind($c)) {
            $mixed = true;
            break;
        }
    }
    if (not $mixed) {
        return $ns;
    }
    def out as list of Node init [];
    for (def c in $ns) {
        if (not fhWhite($c)) {
            $out[] = $c;
        }
    }
    return $out;
}

# fhInlineCtx is `ctx` for inline content.
func fhInlineCtx(ctx as FhCtx) as FhCtx {
    return FhCtx{strict: $ctx.strict, inline: true};
}

# fhBlockCtx is `ctx` for content that may hold blocks.
func fhBlockCtx(ctx as FhCtx) as FhCtx {
    return FhCtx{strict: $ctx.strict, inline: false};
}

# fhKids reads a list of html nodes. A block unwrapped into inline content is
# set off by a space, so its text does not run into its neighbour's.
func fhKids(kids as list of html.Node, ctx as FhCtx) as list of Node {
    def out as list of Node init [];
    def gap as bool init false;
    for (def c in $kids) {
        def block as bool init $ctx.inline and fhIsBlock(fhTag($c));
        $gap = $gap or $block;
        for (def k in fhNode($c, $ctx)) {
            if ($gap and len($out) > 0 and not fhSpaced($out[len($out) - 1], $k)) {
                $out[] = textNode(" ");
            }
            $gap = false;
            $out[] = $k;
        }
        $gap = $gap or $block;
    }
    return $out;
}

# fhIsBlock reports whether an element is one a browser sets on its own lines.
func fhIsBlock(tag as string) as bool {
    return maps.has(FH_BLOCK, $tag) or maps.has(FH_SECTION, $tag) or
        maps.has(FH_PLACED, $tag) or maps.has(FH_OWN_LINE, $tag);
}

# fhSpaced reports whether white space or a line break parts two inline nodes.
func fhSpaced(before as Node, after as Node) as bool {
    return $before.kind == "line_break" or $after.kind == "line_break" or
        regex.matches('\s$', text($before)) or regex.matches('^\s', text($after));
}

# fhInlineKids reads an element's content as inline nodes.
func fhInlineKids(n as html.Node, ctx as FhCtx) as list of Node {
    return fhKids($n.children, fhInlineCtx($ctx));
}

# fhFlowKids reads an element's content as blocks and inline nodes.
func fhFlowKids(n as html.Node, ctx as FhCtx) as list of Node {
    return fhFlow(fhKids($n.children, fhBlockCtx($ctx)));
}

# fhNode reads one html node: none, one or (an unwrapped element) several
# nodes.
func fhNode(n as html.Node, ctx as FhCtx) as list of Node {
    if ($n.kind == html.NodeKind.Text) {
        return [textNode($n.text)];
    }
    if ($n.kind != html.NodeKind.Element) {
        return [];
    }
    def tag as string init fhTag($n);
    if (maps.has(FH_DROP, $tag)) {
        return [];
    }
    if (maps.has(FH_UNWRAP, $tag)) {
        return fhKids($n.children, $ctx);
    }
    if (maps.has(FH_INLINE, $tag)) {
        def styled as Node init nodeOf(FH_INLINE[$tag]);
        $styled.attrs = fhAttrs($n, [], []);
        $styled.children = fhInlineKids($n, $ctx);
        return [$styled];
    }
    match ($tag) {
        when "a" { return [fhAnchor($n, $ctx)]; }
        when "img" { return [fhImage($n)]; }
        when "br" { return [nodeOf("line_break")]; }
        when "code" {
            def cs as Node init nodeOf("codespan");
            $cs.text = fhPlain($n);
            $cs.attrs = fhAttrs($n, [], []);
            return [$cs];
        }
        when "span" { return [fhSpan($n, $ctx)]; }
        when "abbr" {
            def ab as Node init nodeOf("abbr");
            $ab.title = fhAttr($n, "title");
            $ab.attrs = fhAttrs($n, ["title"], []);
            $ab.children = fhInlineKids($n, $ctx);
            return [$ab];
        }
    }
    if (maps.has(FH_BLOCK, $tag) or maps.has(FH_SECTION, $tag)) {
        if ($ctx.inline) {
            if ($ctx.strict) {
                fhFail("a <" + $tag + "> in inline content");
            }
            return fhKids($n.children, $ctx);
        }
        return [fhBlock($tag, $n, $ctx)];
    }
    if (maps.has(FH_PLACED, $tag)) {
        if ($ctx.strict) {
            fhFail("a <" + $tag + "> outside its parent element");
        }
        if ($tag == "colgroup" or $tag == "col") {
            return [];
        }
        return fhLoose($n, $ctx);
    }
    if ($ctx.strict) {
        fhFail("unknown element <" + $tag + ">");
    }
    if (maps.has(FH_OWN_LINE, $tag)) {
        return fhLoose($n, $ctx);
    }
    return fhKids($n.children, $ctx);
}

# fhLoose reads the content of an element that stands on its own lines but has
# no kind: between blocks its text is a paragraph, so it does not run into its
# neighbour's.
func fhLoose(n as html.Node, ctx as FhCtx) as list of Node {
    def kids as list of Node init fhKids($n.children, $ctx);
    if ($ctx.inline) {
        return $kids;
    }
    return fhBlocks($kids);
}

# fhBlock reads a block element in content that may hold blocks.
func fhBlock(tag as string, n as html.Node, ctx as FhCtx) as Node {
    match ($tag) {
        when "h1", "h2", "h3", "h4", "h5", "h6" {
            def h as Node init nodeOf("heading");
            $h.level = convert.toInt($tag[1..2]);
            $h.attrs = fhAttrs($n, [], []);
            $h.children = fhInlineKids($n, $ctx);
            def num as FhNumbered init fhNumbered($h.children, "", false);
            if ($num.number != "") {
                $h.attrs["number"] = $num.number;
                $h.children = $num.rest;
            }
            return $h;
        }
        when "p" {
            def p as Node init nodeOf("paragraph");
            if (fhFirstClass($n) == "rubric") {
                $p.kind = "rubric";
                $p.attrs = fhAttrs($n, [], ["rubric"]);
            } else {
                $p.attrs = fhAttrs($n, [], []);
            }
            $p.children = fhInlineKids($n, $ctx);
            return $p;
        }
        when "ul", "ol", "menu" { return fhList($tag, $n, $ctx); }
        when "dl" { return fhDefList($n, $ctx); }
        when "table" { return fhTable($n, $ctx); }
        when "blockquote" {
            def q as Node init nodeOf("quote");
            $q.attrs = fhAttrs($n, [], []);
            $q.children = fhBlocks(fhKids($n.children, $ctx));
            return $q;
        }
        when "pre" { return fhPre($n); }
        when "figure" { return fhFigure($n, $ctx); }
        when "hr" {
            def hr as Node init nodeOf("thematic_break");
            $hr.attrs = fhAttrs($n, [], []);
            return $hr;
        }
        when "div" { return fhDiv($n, $ctx); }
        when "aside" { return fhAside($n, $ctx); }
        when "nav" {
            if (fhFirstClass($n) == "toc") {
                return fhToc($n);
            }
        }
    }
    return fhContainer($n, $ctx, []);
}

# fhContainer reads a sectioning element as a `container`, its class without
# `consumed`.
func fhContainer(n as html.Node, ctx as FhCtx, consumed as list of string) as Node {
    def c as Node init nodeOf("container");
    $c.attrs = fhAttrs($n, [], $consumed);
    $c.children = fhFlowKids($n, $ctx);
    return $c;
}

# fhAnchor reads an <a>: a note reference as the renderer writes one (class
# `footnote-reference` / `citation-reference`, a bracketed label), a link
# (its href through html.safeUrl), or without an href a `span` (an anchor
# that only carries an id).
func fhAnchor(n as html.Node, ctx as FhCtx) as Node {
    if (not fhHasAttr($n, "href")) {
        def s as Node init nodeOf("span");
        $s.attrs = fhAttrs($n, [], []);
        $s.children = fhInlineKids($n, $ctx);
        return $s;
    }
    def href as string init html.safeUrl(fhAttr($n, "href"));
    def first as string init fhFirstClass($n);
    if ($first == "footnote-reference" or $first == "citation-reference") {
        def label as regex.Match init regex.find('^\[(.*)\]$', fhPlain($n));
        if ($label.start >= 0) {
            def r as Node init nodeOf(strings.replace($first, "-reference", "_ref"));
            $r.url = $href;
            $r.text = $label.groups[0];
            def skip as list of string init ["href"];
            if (fhAttr($n, "role") == "doc-noteref") {
                $skip[] = "role";
            }
            $r.attrs = fhAttrs($n, $skip, [$first]);
            return $r;
        }
    }
    def l as Node init nodeOf("link");
    $l.url = $href;
    $l.title = fhAttr($n, "title");
    $l.attrs = fhAttrs($n, ["href", "title"], []);
    $l.children = fhInlineKids($n, $ctx);
    return $l;
}

# fhImage reads an <img>: its src through html.safeUrl, its alt as the text.
func fhImage(n as html.Node) as Node {
    def img as Node init nodeOf("image");
    $img.url = html.safeUrl(fhAttr($n, "src"));
    $img.text = fhAttr($n, "alt");
    $img.title = fhAttr($n, "title");
    $img.attrs = fhAttrs($n, ["src", "alt", "title"], []);
    return $img;
}

# fhUnwrapped is TeX written between the delimiters `open` and `close`
# without them; `s` itself when it is not.
func fhUnwrapped(s as string, open as string, close as string) as string {
    if (len($s) >= len($open) + len($close) and strings.startsWith($s, $open) and
        strings.endsWith($s, $close)) {
        return $s[len($open)..len($s) - len($close)];
    }
    return $s;
}

# fhSpan reads a <span>: inline maths (class `math`, the renderer's) or a
# `span`.
func fhSpan(n as html.Node, ctx as FhCtx) as Node {
    if (fhFirstClass($n) == "math") {
        def m as Node init nodeOf("math_inline");
        $m.text = fhUnwrapped(fhPlain($n), "\\(", "\\)");
        $m.attrs = fhAttrs($n, [], ["math"]);
        return $m;
    }
    def s as Node init nodeOf("span");
    $s.attrs = fhAttrs($n, [], []);
    $s.children = fhInlineKids($n, $ctx);
    return $s;
}

# fhNumber reads an attribute that is a non-negative number: its digits
# without leading zeros, "0" for zero. Anything else is kind "doctree"; more
# than `maxDigits` digits is kind "limit".
func fhNumber(v as string, what as string, maxDigits as int) as string {
    def t as string init strings.trimSet($v, FH_BLANKS);
    if (not regex.matches('^[0-9]+$', $t)) {
        fhFail($what + " must be a number, got \"" + $v + "\"");
    }
    def digits as string init regex.replace('^0+', $t, "");
    if ($digits == "") {
        return "0";
    }
    if (len($digits) > $maxDigits) {
        fhLimit($what + " " + $digits + " is past the cap");
    }
    return $digits;
}

# fhList reads a <ul>, <ol> or <menu>. An ordered list keeps `start` and
# `type` (as `enumtype`) when they are not the default.
func fhList(tag as string, n as html.Node, ctx as FhCtx) as Node {
    def l as Node init nodeOf("list");
    $l.ordered = $tag == "ol";
    if ($l.ordered) {
        $l.attrs = fhAttrs($n, ["start", "type"], []);
        if (fhHasAttr($n, "start")) {
            def start as string init fhNumber(fhAttr($n, "start"), "an <ol>'s start", 9);
            if ($start != "1") {
                $l.attrs["start"] = $start;
            }
        }
        if (fhHasAttr($n, "type")) {
            def et as string init fhAttr($n, "type");
            if (not regex.matches('^[1aAiI]$', $et)) {
                fhFail("an <ol>'s type must be 1, a, A, i or I, got \"" + $et + "\"");
            }
            if ($et != "1") {
                $l.attrs["enumtype"] = $et;
            }
        }
    } else {
        $l.attrs = fhAttrs($n, [], []);
    }
    def items as list of Node init [];
    for (def c in $n.children) {
        if (fhTag($c) == "li") {
            $items[] = fhItem($c, $ctx);
            continue;
        }
        if (fhWhiteHtml($c)) {
            continue;
        }
        def stray as list of Node init fhNode($c, fhBlockCtx($ctx));
        if (len($stray) == 0) {
            continue;
        }
        if ($ctx.strict) {
            fhFail("a <" + $tag + "> holding something other than <li>");
        }
        # Content between items (a nested list written without its <li>)
        # belongs to the item before it.
        if (len($items) == 0) {
            $items[] = nodeOf("item");
        }
        def last as int init len($items) - 1;
        for (def s in $stray) {
            $items[$last].children[] = $s;
        }
        $items[$last].children = fhFlow($items[$last].children);
    }
    $l.children = $items;
    return $l;
}

# fhItem reads an <li>. One that starts with a checkbox is a task item, as the
# renderer and GitHub write them; the space after the box goes with it.
func fhItem(li as html.Node, ctx as FhCtx) as Node {
    def item as Node init nodeOf("item");
    def kids as list of html.Node init $li.children;
    def first as int init 0;
    while ($first < len($kids) and fhWhiteHtml($kids[$first])) {
        $first = $first + 1;
    }
    if ($first < len($kids) and fhTag($kids[$first]) == "input" and
        strings.lower(fhAttr($kids[$first], "type")) == "checkbox") {
        def checked as bool init fhHasAttr($kids[$first], "checked");
        $kids = $kids[$first + 1..];
        if (len($kids) > 0 and $kids[0].kind == html.NodeKind.Text and
            strings.startsWith($kids[0].text, " ")) {
            $kids[0].text = $kids[0].text[1..];
        }
        def consumed as list of string init [];
        if (fhFirstClass($li) == "task-list-item") {
            $consumed[] = "task-list-item";
        }
        $item.attrs = fhAttrs($li, [], $consumed);
        $item.attrs["task"] = "true";
        $item.attrs["checked"] = "false";
        if ($checked) {
            $item.attrs["checked"] = "true";
        }
    } else {
        $item.attrs = fhAttrs($li, [], []);
    }
    $item.children = fhFlow(fhKids($kids, fhBlockCtx($ctx)));
    return $item;
}

# fhDefList reads a <dl>: <dt> terms and <dd> descriptions, also inside the
# <div> groups HTML allows.
func fhDefList(n as html.Node, ctx as FhCtx) as Node {
    def dl as Node init nodeOf("definition_list");
    $dl.attrs = fhAttrs($n, [], []);
    $dl.children = fhDefParts($n.children, $ctx, []);
    return $dl;
}

func fhDefParts(kids as list of html.Node, ctx as FhCtx, parts as list of Node) as list of Node {
    for (def c in $kids) {
        def tag as string init fhTag($c);
        if ($tag == "dt") {
            def t as Node init nodeOf("def_term");
            $t.attrs = fhAttrs($c, [], []);
            $t.children = fhInlineKids($c, $ctx);
            $parts[] = $t;
            continue;
        }
        if ($tag == "dd") {
            def d as Node init nodeOf("def_desc");
            $d.attrs = fhAttrs($c, [], []);
            $d.children = fhFlowKids($c, $ctx);
            $parts[] = $d;
            continue;
        }
        if ($tag == "div") {
            $parts = fhDefParts($c.children, $ctx, $parts);
            continue;
        }
        if (fhWhiteHtml($c)) {
            continue;
        }
        def stray as list of Node init fhNode($c, fhBlockCtx($ctx));
        if (len($stray) == 0) {
            continue;
        }
        if ($ctx.strict) {
            fhFail("a <dl> holding something other than <dt>, <dd> or <div>");
        }
        # Content outside a term or a description belongs to a description.
        def last as int init len($parts) - 1;
        if ($last < 0 or $parts[$last].kind != "def_desc") {
            $parts[] = nodeOf("def_desc");
            $last = $last + 1;
        }
        for (def s in $stray) {
            $parts[$last].children[] = $s;
        }
        $parts[$last].children = fhFlow($parts[$last].children);
    }
    return $parts;
}

# fhTable reads a <table>: its <caption> as the title (text), the rows of its
# <thead> first, then those of its <tbody>s and its own, then its <tfoot>'s.
# The header rows are the <thead>'s, or without one the leading rows of <th>
# cells alone.
func fhTable(n as html.Node, ctx as FhCtx) as Node {
    def t as Node init nodeOf("table");
    $t.attrs = fhAttrs($n, [], []);
    def head as list of Node init [];
    def body as list of Node init [];
    def foot as list of Node init [];
    def hasHead as bool init false;
    def loose as list of html.Node init [];
    for (def c in $n.children) {
        def tag as string init fhTag($c);
        if ($tag == "tr") {
            $loose[] = $c;
            continue;
        }
        if (len($loose) > 0) {
            for (def r in fhRows($loose, $ctx)) {
                $body[] = $r;
            }
            $loose = [];
        }
        match ($tag) {
            when "caption" {
                $t.title = fhPlain($c);
                def num as FhNumbered init fhNumbered(fhInlineKids($c, $ctx), "Table ", false);
                if ($num.number != "") {
                    $t.attrs["number"] = $num.number;
                    $t.title = "";
                    for (def r in $num.rest) {
                        $t.title = $t.title + $r.text;
                    }
                }
            }
            when "thead" {
                $hasHead = true;
                for (def r in fhRows(fhSectionRows($c, $ctx), $ctx)) {
                    $head[] = $r;
                }
            }
            when "tbody" {
                for (def r in fhRows(fhSectionRows($c, $ctx), $ctx)) {
                    $body[] = $r;
                }
            }
            when "tfoot" {
                for (def r in fhRows(fhSectionRows($c, $ctx), $ctx)) {
                    $foot[] = $r;
                }
            }
            when "colgroup", "col" { continue; }
            else { fhStray($c, $ctx, "a <table> holding something other than rows"); }
        }
    }
    if (len($loose) > 0) {
        for (def r in fhRows($loose, $ctx)) {
            $body[] = $r;
        }
    }
    def headerRows as int init len($head);
    if (not $hasHead) {
        for (def r in $body) {
            if (not fhHeaderRow($r)) {
                break;
            }
            $headerRows = $headerRows + 1;
        }
    }
    for (def r in $body) {
        $head[] = $r;
    }
    for (def r in $foot) {
        $head[] = $r;
    }
    # The renderer writes a <thead> for its default of one header row, also
    # when the table has no rows.
    if ($headerRows != 1 and not ($hasHead and len($head) == 0)) {
        $t.attrs["headerRows"] = "{$headerRows}";
    }
    for (def r in $head) {
        $r.level = 0;
        $t.children[] = $r;
    }
    return $t;
}

# fhHeaderRow reports whether a read row came from <th> cells alone (fhRow
# marks it in `level`, cleared by fhTable).
func fhHeaderRow(r as Node) as bool {
    return $r.level == 1;
}

# fhStray handles content where only some elements belong: whitespace and
# what fromHtml drops are nothing, anything else is refused when strict and
# left out otherwise (a browser moves it out of the table).
func fhStray(n as html.Node, ctx as FhCtx, what as string) {
    if (fhWhiteHtml($n) or $n.kind == html.NodeKind.Raw or maps.has(FH_DROP, fhTag($n))) {
        return;
    }
    if ($ctx.strict) {
        fhFail($what);
    }
}

# fhSectionRows is the <tr> elements of a table section.
func fhSectionRows(sec as html.Node, ctx as FhCtx) as list of html.Node {
    def rows as list of html.Node init [];
    for (def c in $sec.children) {
        if (fhTag($c) == "tr") {
            $rows[] = $c;
        } else {
            fhStray($c, $ctx, "a table section holding something other than <tr>");
        }
    }
    return $rows;
}

# fhRows reads the rows of one table section; a rowspan of 0 spans to the
# section's end.
func fhRows(rows as list of html.Node, ctx as FhCtx) as list of Node {
    def out as list of Node init [];
    def i as int init 0;
    for (def tr in $rows) {
        $out[] = fhRow($tr, len($rows) - $i, $ctx);
        $i = $i + 1;
    }
    return $out;
}

# fhRow reads a <tr>, `left` rows to its section's end (itself included).
func fhRow(tr as html.Node, left as int, ctx as FhCtx) as Node {
    def row as Node init nodeOf("row");
    $row.attrs = fhAttrs($tr, [], []);
    def allTh as bool init true;
    for (def c in $tr.children) {
        def tag as string init fhTag($c);
        if ($tag != "td" and $tag != "th") {
            fhStray($c, $ctx, "a <tr> holding something other than <td> or <th>");
            continue;
        }
        if ($tag == "td") {
            $allTh = false;
        }
        $row.children[] = fhCell($c, $left, $ctx);
    }
    if ($allTh and len($row.children) > 0) {
        $row.level = 1;
    }
    return $row;
}

# fhCell reads a <td> or <th>: `align` left / right / center as the field,
# `colspan` and `rowspan` checked against the tree's cap of 1000.
func fhCell(td as html.Node, left as int, ctx as FhCtx) as Node {
    def cell as Node init nodeOf("cell");
    def align as string init strings.lower(fhAttr($td, "align"));
    def skip as list of string init ["colspan", "rowspan"];
    if ($align == "left" or $align == "right" or $align == "center") {
        $cell.align = $align;
        $skip[] = "align";
    }
    $cell.attrs = fhAttrs($td, $skip, []);
    if (fhHasAttr($td, "colspan")) {
        def cs as string init fhSpanAttr(fhAttr($td, "colspan"), "colspan");
        if ($cs == "0") {
            fhFail("a cell's colspan must be 1-1000, got 0");
        }
        $cell.attrs["colspan"] = $cs;
    }
    if (fhHasAttr($td, "rowspan")) {
        def rs as string init fhSpanAttr(fhAttr($td, "rowspan"), "rowspan");
        if ($rs == "0") {
            $rs = "{$left}";
            if ($left > 1000) {
                fhLimit("a cell's rowspan of 0 spans {$left} rows, past the cap of 1000");
            }
        }
        $cell.attrs["rowspan"] = $rs;
    }
    $cell.attrs = fhInHtmlOrder($td, $cell.attrs);
    $cell.children = fhFlowKids($td, $ctx);
    return $cell;
}

# fhInHtmlOrder is `attrs` in the order the element `n` wrote them, which the
# renderer keeps: the spans read after the other attributes go back to their
# places.
func fhInHtmlOrder(n as html.Node, attrs as map of string to string) as map of string to string {
    def out as map of string to string init {};
    for (def a in $n.attrs) {
        def name as string init strings.lower($a.name);
        if (maps.has($attrs, $name) and not maps.has($out, $name)) {
            $out[$name] = $attrs[$name];
        }
    }
    return $out;
}

# fhSpanAttr reads a cell's colspan or rowspan: a number up to 1000 (the
# tree's cap), kind "limit" past it.
func fhSpanAttr(v as string, name as string) as string {
    def digits as string init fhNumber($v, "a cell's " + $name, 4);
    if (convert.toInt($digits) > 1000) {
        fhLimit("a cell's " + $name + " " + $digits + " is past the cap of 1000");
    }
    return $digits;
}

# fhPre reads a <pre> as a code block: a sole <code> child's `language-*`
# class is its language, the text its content. A newline right after <pre>
# is not content, as HTML parses it.
func fhPre(n as html.Node) as Node {
    def code as Node init nodeOf("code");
    $code.attrs = fhAttrs($n, [], []);
    def inner as int init -1;
    def i as int init 0;
    def sole as bool init true;
    for (def c in $n.children) {
        if (fhTag($c) == "code" and $inner < 0) {
            $inner = $i;
        } elseif (not fhWhiteHtml($c)) {
            $sole = false;
        }
        $i = $i + 1;
    }
    if ($sole and $inner >= 0) {
        def el as html.Node init $n.children[$inner];
        for (def t in fhTokens(fhAttr($el, "class"))) {
            if (strings.startsWith($t, "language-") and len($t) > 9) {
                $code.lang = $t[9..];
                break;
            }
        }
        $code.text = fhPlain($el);
        return $code;
    }
    def text as string init fhPlain($n);
    if (len($n.children) > 0 and $n.children[0].kind == html.NodeKind.Text and
        strings.startsWith($text, "\n")) {
        $text = $text[1..];
    }
    $code.text = $text;
    return $code;
}

# fhFigure reads a <figure>: its content, and its <figcaption> as the
# `caption` (a first paragraph, or the whole when it is inline) and a
# `legend` (a <div class="legend">, the renderer's, and the rest).
func fhFigure(n as html.Node, ctx as FhCtx) as Node {
    def fig as Node init nodeOf("figure");
    $fig.attrs = fhAttrs($n, [], []);
    def kids as list of Node init [];
    for (def c in $n.children) {
        if (fhTag($c) == "figcaption") {
            for (def part in fhFigcaption($c, $ctx)) {
                $kids[] = $part;
            }
        } else {
            for (def k in fhNode($c, $ctx)) {
                $kids[] = $k;
            }
        }
    }
    # The renderer's number label opens the first caption, or is a caption
    # of its own when the figure has none.
    def k as int init 0;
    while ($k < len($kids) and $kids[$k].kind != "caption") {
        $k = $k + 1;
    }
    if ($k < len($kids)) {
        def num as FhNumbered init fhNumbered($kids[$k].children, "Figure ", true);
        if ($num.number != "" and $num.captioned) {
            $fig.attrs["number"] = $num.number;
            $kids[$k].children = $num.rest;
        } elseif ($num.number != "" and len($kids[$k].attrs) == 0) {
            $fig.attrs["number"] = $num.number;
            def kept as list of Node init [];
            for (def i in 0..len($kids)) {
                if ($i != $k) {
                    $kept[] = $kids[$i];
                }
            }
            $kids = $kept;
        }
    }
    $fig.children = fhFlow($kids);
    return $fig;
}

# What a leading number label of the renderer's reads as: the number ("" for
# no label), the content after the label and its space, and whether the label
# came with a colon (a caption follows it).
def struct FhNumbered {
    number as string,
    rest as list of Node,
    captioned as bool
};

# fhNumbered reads the label renderHtml writes in front of a numbered node's
# content: a first `<span class="number">` holding text alone, then one space
# and the content. A heading's label is its number (`prefix` ""); a
# caption's is `prefix` and the number, with a colon when a caption follows
# (an empty one when `emptyAfterColon`), without one when the label stands
# alone. Any other shape is no label: the span stays a span.
func fhNumbered(ns as list of Node, prefix as string, emptyAfterColon as bool) as FhNumbered {
    def none as FhNumbered init FhNumbered{number: "", rest: $ns, captioned: false};
    if (len($ns) == 0) {
        return $none;
    }
    def s as Node init $ns[0];
    if ($s.kind != "span" or len($s.attrs) != 1 or attr($s, "class") != "number" or
        len($s.children) != 1 or not plainTextNode($s.children[0]) or $s.children[0].text == "") {
        return $none;
    }
    def label as string init $s.children[0].text;
    def rest as list of Node init $ns[1..];
    def followed as bool init len($rest) > 0;
    if ($followed) {
        if (not plainTextNode($rest[0]) or not strings.startsWith($rest[0].text, " ")) {
            return $none;
        }
        $rest[0].text = $rest[0].text[1..];
        if ($rest[0].text == "") {
            $rest = $rest[1..];
        }
    }
    if ($prefix == "") {
        return FhNumbered{number: $label, rest: $rest, captioned: $followed};
    }
    if (not strings.startsWith($label, $prefix)) {
        return $none;
    }
    def num as string init $label[len($prefix)..];
    def colon as bool init strings.endsWith($num, ":");
    if ($colon) {
        $num = $num[..len($num) - 1];
    }
    if ($num == "" or ($colon and not $followed and not $emptyAfterColon) or
        (not $colon and $followed)) {
        return $none;
    }
    return FhNumbered{number: $num, rest: $rest, captioned: $colon};
}

func fhFigcaption(fc as html.Node, ctx as FhCtx) as list of Node {
    def read as list of Node init fhKids($fc.children, fhBlockCtx($ctx));
    def inline as bool init true;
    for (def k in $read) {
        if (not fhInlineKind($k)) {
            $inline = false;
        }
    }
    if ($inline) {
        def white as bool init true;
        for (def k in $read) {
            if (not fhWhite($k)) {
                $white = false;
            }
        }
        if ($white) {
            return [];
        }
        def cap as Node init nodeOf("caption");
        $cap.children = $read;
        return [$cap];
    }
    def parts as list of Node init [];
    def captioned as bool init false;
    for (def c in $fc.children) {
        def tag as string init fhTag($c);
        if ($tag == "p" and not $captioned) {
            def cap as Node init nodeOf("caption");
            $cap.attrs = fhAttrs($c, [], []);
            $cap.children = fhInlineKids($c, $ctx);
            $parts[] = $cap;
            $captioned = true;
            continue;
        }
        if ($tag == "div" and fhFirstClass($c) == "legend") {
            def leg as Node init nodeOf("legend");
            $leg.attrs = fhAttrs($c, [], ["legend"]);
            $leg.children = fhFlowKids($c, $ctx);
            $parts[] = $leg;
            continue;
        }
        if (fhWhiteHtml($c)) {
            continue;
        }
        def more as list of Node init fhNode($c, fhBlockCtx($ctx));
        if (len($more) == 0) {
            continue;
        }
        def last as int init len($parts) - 1;
        if ($last < 0 or $parts[$last].kind != "legend") {
            $parts[] = nodeOf("legend");
            $last = $last + 1;
        }
        for (def m in $more) {
            $parts[$last].children[] = $m;
        }
        $parts[$last].children = fhFlow($parts[$last].children);
    }
    return $parts;
}

# fhFirstChild is the index of an element's first child that is not
# whitespace (-1 for none).
func fhFirstChild(n as html.Node) as int {
    def i as int init 0;
    for (def c in $n.children) {
        if (not fhWhiteHtml($c)) {
            return $i;
        }
        $i = $i + 1;
    }
    return -1;
}

# fhTitled reports whether an element's first child is a <p> (or `tag`) of
# the class `cls`, the title the renderer writes for an admonition, a topic,
# a contents list or a note.
func fhTitled(n as html.Node, tag as string, cls as string) as bool {
    def at as int init fhFirstChild($n);
    return $at >= 0 and fhTag($n.children[$at]) == $tag and
        fhFirstClass($n.children[$at]) == $cls;
}

# fhAfterTitle is an element's children after its title (fhTitled).
func fhAfterTitle(n as html.Node) as list of html.Node {
    return $n.children[fhFirstChild($n) + 1..];
}

# fhDiv reads a <div>: maths (class `math`), a line block (`line-block`), an
# admonition (`admonition` with a `p.admonition-title`), else a `container`.
func fhDiv(n as html.Node, ctx as FhCtx) as Node {
    def tokens as list of string init fhTokens(fhAttr($n, "class"));
    if (len($tokens) == 0) {
        return fhContainer($n, $ctx, []);
    }
    match ($tokens[0]) {
        when "math" {
            def m as Node init nodeOf("math");
            $m.text = fhUnwrapped(fhPlain($n), "\\[", "\\]");
            $m.attrs = fhAttrs($n, [], ["math"]);
            return $m;
        }
        when "line-block" { return fhLineBlock($n, $ctx); }
        when "admonition" {
            if (len($tokens) > 1 and fhTitled($n, "p", "admonition-title")) {
                return fhAdmonition($n, $tokens, $ctx);
            }
        }
    }
    return fhContainer($n, $ctx, []);
}

# fhAdmonition reads an admonition: its kind from an `admonition-<kind>`
# class (the renderer's) or the class after `admonition` (Sphinx's), its
# title unless it is the kind's own label.
func fhAdmonition(n as html.Node, tokens as list of string, ctx as FhCtx) as Node {
    def ad as Node init nodeOf("admonition");
    def kindToken as string init $tokens[1];
    for (def t in $tokens[1..]) {
        if (strings.startsWith($t, "admonition-") and len($t) > 11) {
            $kindToken = $t;
            break;
        }
    }
    $ad.lang = strings.trimPrefix($kindToken, "admonition-");
    $ad.attrs = fhAttrs($n, [], ["admonition", $kindToken]);
    def label as string init fhPlain($n.children[fhFirstChild($n)]);
    if ($label != capitalise($ad.lang)) {
        $ad.title = $label;
    }
    $ad.children = fhBlocks(fhKids(fhAfterTitle($n), fhBlockCtx($ctx)));
    return $ad;
}

# fhLineBlock reads a <div class="line-block">: its <div class="line">s and
# nested line blocks. A line of a lone <br> is an empty one.
func fhLineBlock(n as html.Node, ctx as FhCtx) as Node {
    def lb as Node init nodeOf("line_block");
    $lb.attrs = fhAttrs($n, [], ["line-block"]);
    for (def c in $n.children) {
        if (fhTag($c) == "div" and fhFirstClass($c) == "line-block") {
            $lb.children[] = fhLineBlock($c, $ctx);
            continue;
        }
        if (fhWhiteHtml($c)) {
            continue;
        }
        def line as Node init nodeOf("line");
        if (fhTag($c) == "div" and fhFirstClass($c) == "line") {
            $line.attrs = fhAttrs($c, [], ["line"]);
            $line.children = fhInlineKids($c, $ctx);
            if (len($line.children) == 1 and $line.children[0].kind == "line_break") {
                $line.children = [];
            }
        } else {
            def stray as list of Node init fhNode($c, fhInlineCtx($ctx));
            if (len($stray) == 0) {
                continue;
            }
            if ($ctx.strict) {
                fhFail("a line block holding something other than lines");
            }
            $line.children = $stray;
        }
        $lb.children[] = $line;
    }
    return $lb;
}

# fhAside reads an <aside>: a footnote or citation (class `footnote` /
# `citation` and a `span.label`, the renderer's), a topic (`topic`), else a
# `container`.
func fhAside(n as html.Node, ctx as FhCtx) as Node {
    def first as string init fhFirstClass($n);
    if (($first == "footnote" or $first == "citation") and fhTitled($n, "span", "label")) {
        return fhNote($first, $n, $ctx);
    }
    if ($first == "topic") {
        def t as Node init nodeOf("topic");
        $t.attrs = fhAttrs($n, [], ["topic"]);
        def kids as list of html.Node init $n.children;
        if (fhTitled($n, "p", "topic-title")) {
            $t.title = fhPlain($n.children[fhFirstChild($n)]);
            $kids = fhAfterTitle($n);
        }
        $t.children = fhBlocks(fhKids($kids, fhBlockCtx($ctx)));
        return $t;
    }
    return fhContainer($n, $ctx, []);
}

# fhNote reads a footnote or citation: its bracketed label, the target of
# its back link (`backref`), and its content.
func fhNote(kind as string, n as html.Node, ctx as FhCtx) as Node {
    def note as Node init nodeOf($kind);
    def skip as list of string init [];
    if ($kind == "footnote" and fhAttr($n, "role") == "doc-footnote") {
        $skip[] = "role";
    }
    $note.attrs = fhAttrs($n, $skip, [$kind]);
    def span as html.Node init $n.children[fhFirstChild($n)];
    def label as string init fhPlain($span);
    def bracketed as regex.Match init regex.find('^\[(.*)\]$', $label);
    if ($bracketed.start >= 0) {
        $label = $bracketed.groups[0];
    }
    if ($label != "") {
        $note.attrs["label"] = $label;
    }
    for (def c in $span.children) {
        if (fhTag($c) == "a" and fhAttr($c, "role") == "doc-backlink" and
            strings.startsWith(fhAttr($c, "href"), "#") and len(fhAttr($c, "href")) > 1) {
            $note.attrs["backref"] = fhAttr($c, "href")[1..];
            break;
        }
    }
    $note.children = fhFlow(fhKids(fhAfterTitle($n), fhBlockCtx($ctx)));
    return $note;
}

# fhToc reads a <nav class="toc">, the renderer's contents list: its title,
# and in `level` the number of entries its list has, which fhTocDepths turns
# into the `depth` that lists as many headings.
func fhToc(n as html.Node) as Node {
    def toc as Node init nodeOf("toc");
    def skip as list of string init [];
    if (fhAttr($n, "role") == "doc-toc") {
        $skip[] = "role";
    }
    $toc.attrs = fhAttrs($n, $skip, ["toc"]);
    def kids as list of html.Node init $n.children;
    if (fhTitled($n, "p", "toc-title")) {
        $toc.title = fhPlain($n.children[fhFirstChild($n)]);
        $kids = fhAfterTitle($n);
    }
    def entries as int init 0;
    for (def c in $kids) {
        $entries = $entries + fhCountItems($c);
    }
    $toc.level = $entries;
    return $toc;
}

# fhCountItems counts the <li> elements under `n`.
func fhCountItems(n as html.Node) as int {
    def count as int init 0;
    if (fhTag($n) == "li") {
        $count = 1;
    }
    for (def c in $n.children) {
        $count = $count + fhCountItems($c);
    }
    return $count;
}

# fhHasToc reports whether a tree holds a `toc`.
func fhHasToc(n as Node) as bool {
    if ($n.kind == "toc") {
        return true;
    }
    for (def c in $n.children) {
        if (fhHasToc($c)) {
            return true;
        }
    }
    return false;
}

# fhTocDepths gives each `toc` under `n` the depth that lists as many headings
# as its entry count (in `level`, cleared): none when all levels do, else the
# deepest that does. A count no depth gives sets none.
func fhTocDepths(n as Node, t as TocTotals) as Node {
    if ($n.kind == "toc") {
        def depth as int init 0;
        for (def d in 1..7) {
            if ($t.entries[$d] == $n.level) {
                $depth = $d;
            }
        }
        $n.level = 0;
        if ($depth > 0 and $depth < 6) {
            $n.attrs["depth"] = "{$depth}";
        }
        return $n;
    }
    def i as int init 0;
    for (def c in $n.children) {
        $n.children[$i] = fhTocDepths($c, $t);
        $i = $i + 1;
    }
    return $n;
}

# fhHead finds the <head> under a parsed document's root or its <html>
# (an empty html.Node when there is none).
func fhHead(n as html.Node) as html.Node {
    for (def c in $n.children) {
        def tag as string init fhTag($c);
        if ($tag == "head") {
            return $c;
        }
        if ($tag == "html") {
            def inHtml as html.Node init fhHead($c);
            if (fhTag($inHtml) == "head") {
                return $inHtml;
            }
        }
    }
    def none as html.Node;
    return $none;
}

# fhLang is the `lang` of the root's <html> ("" for none).
func fhLang(n as html.Node) as string {
    if (fhTag($n) == "html") {
        return fhAttr($n, "lang");
    }
    for (def c in $n.children) {
        if (fhTag($c) == "html") {
            return fhAttr($c, "lang");
        }
    }
    return "";
}

# fhKeywords splits a `keywords` <meta> element's content at its commas.
func fhKeywords(content as string) as list of string {
    def out as list of string init [];
    for (def k in strings.split($content, ",")) {
        def kw as string init strings.trimSet($k, FH_BLANKS);
        if ($kw != "") {
            $out[] = $kw;
        }
    }
    return $out;
}

# fhMeta reads a page's metadata as renderHtml's standalone page writes it:
# <html lang>, <title>, and the <meta> elements `author` (one per author),
# `description` (the subtitle), `dcterms.date` and `keywords` (comma-separated).
func fhMeta(n as html.Node) as Meta {
    def m as Meta;
    $m.lang = fhLang($n);
    def head as html.Node init fhHead($n);
    for (def c in $head.children) {
        def tag as string init fhTag($c);
        if ($tag == "title") {
            $m.title = fhPlain(html.element("span", [], $c.children));
            continue;
        }
        if ($tag != "meta") {
            continue;
        }
        def content as string init fhAttr($c, "content");
        match (strings.lower(fhAttr($c, "name"))) {
            when "author" { $m.authors[] = $content; }
            when "description" { $m.subtitle = $content; }
            when "dcterms.date" { $m.date = $content; }
            when "keywords" { $m.keywords = fhKeywords($content); }
        }
    }
    return $m;
}

/**
 * Read an HTML tree (an `html.parse` result, or an element of one) as a
 * document. The semantic elements map onto their kinds: `h1`-`h6`, `p`,
 * `ul` / `ol` / `menu` (an `ol`'s `start` and `type`), `li` (a leading
 * checkbox makes a task item), `dl` / `dt` / `dd`, `table` (`caption`,
 * `thead` / `tbody` / `tfoot`, `colspan` / `rowspan`, a cell's `align`),
 * `blockquote`, `pre` / `code` (a `language-*` class), `figure` /
 * `figcaption`, `em` / `i`, `strong` / `b`, `s` / `del` / `strike`, `mark`,
 * `sub`, `sup`, `u`, `code`, `cite`, `abbr`, `a` (without an href a `span`),
 * `img`, `br`, `hr`; `div` and the sectioning elements (`section`, `article`,
 * `main`, `header`, `footer`, `address`, `aside`, `nav`) become `container`s,
 * a `span` a `span`. What `renderHtml` writes reads back as the node it came
 * from (`div.math`, `span.math`, `nav.toc`, footnotes and citations,
 * admonitions, topics, rubrics, line blocks, note references), so
 * `renderHtml(fromHtml(html.parse(renderHtml(t))))` is `renderHtml(t)`, but
 * for an `html_block`: escaped, it is text between blocks, which reads back
 * as a paragraph.
 *
 * Each node keeps the attributes the HTML renderer writes (`id`, `class`,
 * `lang`, `title`, `dir`, `role`, `width`, `height`, `data-*`, `aria-*`, ...);
 * others, `style` and the event handlers among them, are left out. Link and
 * image URLs pass `html.safeUrl` (`javascript:` becomes `#`). Scripts, styles,
 * templates, embedded content (`iframe`, `object`, `video`, `svg`, ...),
 * forms' controls and the `head` are left out with their content; the
 * comments are gone already. A standalone page's `<title>`, `<html lang>` and
 * `author`, `description`, `dcterms.date` and `keywords` `<meta>` elements
 * become the document's `meta`. Text is kept as written (whitespace between
 * blocks aside), and the result is in normal form (`normalize`).
 * @param node {html.Node} the HTML tree
 * @param opts? {HtmlReadOptions} the options (`HtmlReadOptions{}` when left
 *   out: lenient)
 * @return {Node} the document
 * @throws {Error} kind "doctree": with `strict`, an unknown element, one out
 *   of its place or a block in inline content; an `ol`'s `start` or `type`
 *   or a cell's `colspan` / `rowspan` that is not a number the tree takes
 * @throws {Error} kind "limit": HTML deeper than 200 levels, of more than
 *   500,000 nodes or 4 MiB of text; a `colspan` or `rowspan` over 1000
 * @example
 * import "html.j" as html;
 * import "doctree.j" as doctree;
 * def doc as doctree.Node init doctree.fromHtml(
 *     html.parse("<h1>Hi</h1><p>Some <em>text</em>.</p>"), doctree.HtmlReadOptions{});
 */
export func fromHtml(node as html.Node, opts? as HtmlReadOptions) as Node {
    fhMeasure($node, 1, FhSize{nodes: 0, text: 0});
    def ctx as FhCtx init FhCtx{strict: $opts.strict, inline: false};
    def doc as Node init nodeOf("document");
    $doc.meta = fhMeta($node);
    $doc.children = fhBlocks(fhNode($node, $ctx));
    if (fhHasToc($doc)) {
        def gi as GenIndex init GenIndex{headings: [], targets: {}};
        for (def b in $doc.children) {
            $gi = indexInto($gi, $b);
        }
        $doc = fhTocDepths($doc, tocTotals($gi));
    }
    $doc = normalize($doc);
    checkTree($doc, "", "/root", 1, MAX_JSON_NODES, JSON_VERSION);
    return $doc;
}
