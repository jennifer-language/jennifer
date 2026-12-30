# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * Build an HTML element tree and render it to a correctly escaped HTML5 string.
 * Pure Jennifer over `strings` and `lists` - a writer, not a parser, so it has
 * no dependency on an XML parser: serialization is a handful of string
 * operations. The shared output layer any HTML-emitting consumer reuses (a
 * Markdown renderer, a documentation generator, a view layer). Text nodes are
 * escaped on render (`&` `<` `>`); attribute values also escape `"`; a `raw`
 * node passes through verbatim for already-trusted markup. Void elements (`br`,
 * `img`, ...) render without a closing tag and drop children.
 * @module html
 * @note `raw` is unescaped; pass data-driven `href` / `src` through `safeUrl`.
 *   Selector steps match direct children; there is no `//`.
 * @example
 * use io;
 * import "html.j" as html;
 * def kids as list of html.Node init [];
 * $kids[] = html.text("hi & bye");
 * def p as html.Node init html.element("p", [], $kids);
 * io.printf("%s\n", html.render($p));   # <p>hi &amp; bye</p>
 */

use strings;
use lists;
use convert;
use regex;
use encoding;
use maps;

/**
 * The kind of an HTML node: `Element` (a tag with attributes and children),
 * `Text` (escaped text content), or `Raw` (verbatim, already-trusted markup).
 */
export def enum NodeKind {
    Element,
    Text,
    Raw
};

/**
 * A node is one of three kinds, tagged by `kind`: "element" (tag + attrs +
 * children), "text" (escaped content), or "raw" (verbatim content). The
 * constructors below are the intended way to build one.
 * @field kind {NodeKind} the node kind (`Element`, `Text`, or `Raw`)
 * @field tag {string} the element tag name (element nodes only)
 * @field attrs {list of Attr} the element's attributes (element nodes only)
 * @field children {list of Node} the element's child nodes (element nodes only)
 * @field text {string} the content of a text or raw node
 */
export def struct Node {
    kind as NodeKind,
    tag as string,
    attrs as list of Attr,
    children as list of Node,
    text as string
};

/**
 * One HTML attribute. A normal attribute has a name and a value and renders as
 * `name="value"`; a boolean attribute (`boolean: true`, built by `boolAttr`)
 * carries no value and renders as the bare name (`disabled`, `checked`, ...).
 * @field name {string} the attribute name
 * @field value {string} the attribute value (escaped on render; empty for a boolean attribute)
 * @field boolean {bool} true for a valueless boolean attribute (rendered as the bare name)
 */
export def struct Attr {
    name as string,
    value as string,
    boolean as bool
};

# The HTML5 void elements: they never have a closing tag or children.
def const VOID as list of string init [
    "area",
    "base",
    "br",
    "col",
    "embed",
    "hr",
    "img",
    "input",
    "link",
    "meta",
    "param",
    "source",
    "track",
    "wbr"
]; # lint-disable: L203

# --- constructors (exported) ---------------------------------------

/**
 * Build an element node from a tag, its attributes, and its children. Pass `[]`
 * for either when there are none.
 * @param tag {string} the element tag name
 * @param attrs {list of Attr} the element's attributes
 * @param children {list of Node} the element's child nodes
 * @return {Node} the element node
 * @throws {Error} kind "html" when the tag name does not match `[A-Za-z][A-Za-z0-9-]*`; the message
 *   quotes it with control characters escaped
 */
export func element(tag as string, attrs as list of Attr, children as list of Node) as Node {
    checkName($tag, "tag");
    return Node{kind: NodeKind.Element, tag: $tag, attrs: $attrs, children: $children, text: ""};
}

/**
 * Build a text node; its content is HTML-escaped on render.
 * @param s {string} the text content
 * @return {Node} the text node
 */
export func text(s as string) as Node {
    return Node{kind: NodeKind.Text, tag: "", attrs: [], children: [], text: $s};
}

/**
 * Build a node whose content is emitted verbatim - for already-trusted markup
 * only, since it is not escaped.
 * @param s {string} the verbatim markup
 * @return {Node} the raw node
 */
export func raw(s as string) as Node {
    return Node{kind: NodeKind.Raw, tag: "", attrs: [], children: [], text: $s};
}

/**
 * Build one name/value attribute for an element.
 * @param name {string} the attribute name
 * @param value {string} the attribute value
 * @return {Attr} the attribute
 * @throws {Error} kind "html" when the attribute name does not match `[A-Za-z][A-Za-z0-9-]*`; the
 *   message quotes it with control characters escaped
 */
export func attr(name as string, value as string) as Attr {
    checkName($name, "attribute");
    return Attr{name: $name, value: $value, boolean: false};
}

/**
 * Build a boolean (valueless) HTML attribute - `disabled`, `checked`,
 * `selected`, `required`, `readonly`, `multiple`, `autofocus`, and the like.
 * It renders as the bare name (`<input disabled>`), not `name=""`. The name is
 * validated exactly as `attr` validates it.
 * @param name {string} the attribute name
 * @return {Attr} the boolean attribute
 * @throws {Error} kind "html" when the attribute name does not match `[A-Za-z][A-Za-z0-9-]*`; the
 *   message quotes it with control characters escaped
 */
export func boolAttr(name as string) as Attr {
    checkName($name, "attribute");
    return Attr{name: $name, value: "", boolean: true};
}

# --- escaping (private + one public helper) ------------------------

/**
 * Return s with every HTML metacharacter replaced by an entity: `&` (first, so an
 * escaped entity is not re-escaped), `<`, `>`, `"` and `'`. The result is safe in
 * text content and inside a single- or double-quoted attribute value, so a
 * hand-built `'<input value="' + html.escape($q) + '">'` cannot break out of the
 * quotes. It does not make a URL safe: gate an `href` / `src` with `safeUrl`.
 * @param s {string} the string to escape
 * @return {string} the escaped string
 */
export func escape(s as string) as string {
    def out as string init escapeText($s);
    $out = strings.replace($out, '"', "&quot;");
    return strings.replace($out, "'", "&#39;");
}

# escapeText escapes the text-context metacharacters only (`&` first, `<`, `>`);
# render uses it for text nodes, where quotes are inert and stay readable.
func escapeText(s as string) {
    def out as string init strings.replace($s, "&", "&amp;");
    $out = strings.replace($out, "<", "&lt;");
    return strings.replace($out, ">", "&gt;");
}

# escapeAttr additionally escapes the double quote, since render writes every
# attribute value inside double quotes.
func escapeAttr(s as string) {
    def out as string init escapeText($s);
    return strings.replace($out, '"', "&quot;");
}

# --- name + URL safety (validation) --------------------------------

# validName reports whether s is a safe HTML tag or attribute name: a letter,
# then letters, digits, or '-'. This is the `^[A-Za-z][A-Za-z0-9-]*$` shape.
# A name outside it (a space, '>', '=', '/', a quote) is how a data-driven tag
# or attribute forges markup - `attr("x onclick=alert(1)", "y")` would emit a
# live event handler - so both constructors reject it.
func validName(s as string) {
    return regex.matches('^[A-Za-z][A-Za-z0-9-]*$', $s);
}

# RENDER_NAME is what render accepts as a tag or attribute name: anything that
# cannot end the name early or break out of the tag (whitespace, a quote, `<`,
# `>`, `/`, `=`, a control character). The constructors enforce the stricter
# validName; this is the backstop for a Node / Attr built as a struct literal or
# read by `parse` (which keeps names such as Vue's `@click`).
def const RENDER_NAME as string init "^[^\\s\"'<>/=\\x00-\\x1f\\x7f]+$";

# NAME_CHAR_BAD is one character RENDER_NAME refuses; parse turns each into
# U+FFFD in a tag name, so every tree it returns renders.
def const NAME_CHAR_BAD as string init "[\\s\"'<>/=\\x00-\\x1f\\x7f]";

# SHOWN_NAME caps how much of a refused name an error message repeats.
def const SHOWN_NAME as int init 64;

# quotedName is a refused name as an error message repeats it, quoted the way
# Go's %q does: `"` and `\` escaped, CR / LF / tab as `\r` / `\n` / `\t`, any
# other control, format or line / paragraph separator character as its UTF-8
# bytes in `\xNN`, and cut to SHOWN_NAME characters ("..." after the quote).
# The name is caller or document data, so a raw CR / LF could forge log lines.
func quotedName(name as string) {
    def cut as string init $name;
    def more as string init "";
    if (len($name) > SHOWN_NAME) {
        $cut = $name[..SHOWN_NAME];
        $more = "...";
    }
    def out as string init "\"";
    for (def i in 0..len($cut)) {
        $out = $out + escapedChar($cut[$i..$i + 1]);
    }
    return $out + "\"" + $more;
}

# escapedChar is one character of a name as quotedName writes it.
func escapedChar(c as string) {
    match ($c) {
        when "\"" { return "\\\""; }
        when "\\" { return "\\\\"; }
        when "\n" { return "\\n"; }
        when "\r" { return "\\r"; }
        when "\t" { return "\\t"; }
    }
    if (not regex.matches('[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]', $c)) {
        return $c;
    }
    def hex as string init encoding.toText("hex", encoding.encode("utf-8", $c));
    def out as string init "";
    for (def j in 0..len($hex) // 2) {
        $out = $out + "\\x" + $hex[$j * 2..$j * 2 + 2];
    }
    return $out;
}

# renderName returns a name unchanged when render may emit it, else throws.
func renderName(name as string, what as string) {
    if (not regex.matches(RENDER_NAME, $name)) {
        throw Error{
            kind: "html",
            message: "html: cannot render " + $what + " name " + quotedName($name)
        };
    }
    return $name;
}

# checkName throws when a tag / attribute name is not validName.
func checkName(name as string, what as string) {
    if (not validName($name)) {
        throw Error{
            kind: "html",
            message: "html: illegal " + $what + " name (must match [A-Za-z][A-Za-z0-9-]*): " +
                quotedName($name)
        };
    }
    return;
}

/**
 * Return a URL safe to place in an `href` / `src` attribute, or `"#"` if its
 * scheme is not one of `http` / `https` / `mailto`. Whitespace and control
 * characters are ignored while reading the scheme (so `"java\tscript:..."` is
 * still caught), and a relative reference (no scheme) is returned unchanged.
 * This is the anti-XSS gate for building links from untrusted input.
 * @param url {string} the URL to check
 * @return {string} the URL if its scheme is allowed, else `"#"`
 */
export func safeUrl(url as string) as string {
    # Drop whitespace / control characters (codepoint <= 32) before reading the
    # scheme so "java\tscript:" is still caught, then split by rune (not byte): a
    # non-ASCII URL must not error, and the scheme we test for is ASCII anyway.
    def probe as list of string init strings.chars(regex.replace('[\x00-\x20]+', $url, ""));
    if (len($probe) == 0) {
        return $url;
    }
    # The scheme is the run before the first ':', but only if that ':' comes
    # before any '/', '?', or '#' (else there is no scheme and the reference is
    # relative, hence safe). Index the char list directly (O(1) per char) and
    # collect the scheme into a list joined once, so a long or delimiter-less URL
    # is O(n), where a substring-per-char recount plus `+=` concat is O(n^2).
    # No allowed scheme is more than a few characters, so the run is also capped:
    # a longer prefix cannot match and is not accumulated (the scan still walks to
    # the delimiter to decide hasScheme correctly).
    def scheme as list of string init [];
    def hasScheme as bool init false;
    def j as int init 0;
    def pn as int init len($probe);
    while ($j < $pn) {
        def ch as string init $probe[$j];
        if ($ch == ":") {
            $hasScheme = true;
            break;
        }
        if ($ch == "/" or $ch == "?" or $ch == "#") {
            break;
        }
        if (len($scheme) <= 64) {
            $scheme[] = $ch;
        }
        $j = $j + 1;
    }
    if (not $hasScheme) {
        return $url;
    }
    def low as string init strings.lower(strings.join($scheme, ""));
    if ($low == "http" or $low == "https" or $low == "mailto") {
        return $url;
    }
    return "#";
}

# --- rendering (exported) ------------------------------------------

# isVoid reports whether a tag is an HTML5 void element (case-insensitive).
func isVoid(tag as string) {
    return lists.contains(VOID, strings.lower($tag));
}

# renderAttrs renders a leading-space-separated attribute list. Under `xhtml` a
# boolean attribute renders as `name="name"` (XML has no minimized attributes)
# rather than the bare HTML5 name, and what XML does not allow is refused (a
# second attribute of a name, a name outside its name syntax).
func renderAttrs(attrs as list of Attr, xhtml as bool) {
    def parts as list of string init [];
    for (def a in $attrs) {
        def name as string init renderName($a.name, "attribute");
        if ($xhtml) {
            checkXmlName($name, "attribute");
        }
        if ($a.boolean) {
            if ($xhtml) {
                $parts[] = " " + $name + "=\"" + $name + "\"";
            } else {
                $parts[] = " " + $name;
            }
        } elseif ($xhtml) {
            $parts[] = " " + $name + "=\"" + escapeAttr(xmlChars($a.value)) + "\"";
        } else {
            $parts[] = " " + $name + "=\"" + escapeAttr($a.value) + "\"";
        }
    }
    if ($xhtml and len($attrs) > 1 and len(uniqueAttrs($attrs)) < len($attrs)) {
        throw Error{kind: "html", message: "html: XHTML has no two attributes of one name"};
    }
    return strings.join($parts, "");
}

# uniqueAttrs is attrs less every attribute whose name came before.
func uniqueAttrs(attrs as list of Attr) as list of Attr {
    if (len($attrs) < 2) {
        return $attrs;
    }
    def seen as map of string to bool init {};
    def out as list of Attr init [];
    for (def a in $attrs) {
        if (not maps.has($seen, $a.name)) {
            $seen[$a.name] = true;
            $out[] = $a;
        }
    }
    return $out;
}

# XML_NAME is an XML name, for the ASCII part: a letter, `_`, `:` or a
# non-ASCII character, then also digits, `-` and `.`.
def const XML_NAME as string init '^[A-Za-z_:\x{80}-\x{10FFFF}][A-Za-z0-9_:.\x{80}-\x{10FFFF}-]*$';
# XML_CHAR_BAD is a character no XML 1.0 document may hold, not even escaped.
def const XML_CHAR_BAD as string init '[\x00-\x08\x0B\x0C\x0E-\x1F\x{FFFE}\x{FFFF}]';

# checkXmlName refuses a tag or attribute name XML does not allow.
func checkXmlName(name as string, what as string) {
    if (not regex.matches(XML_NAME, $name)) {
        throw Error{
            kind: "html",
            message: "html: XHTML allows no " + $what + " name " + quotedName($name)
        };
    }
    return;
}

# xmlChars is s with each character XML forbids replaced by U+FFFD.
func xmlChars(s as string) as string {
    return regex.replace(XML_CHAR_BAD, $s, "\uFFFD");
}

# renderNode serializes a node and its subtree. When `xhtml` is true the output
# is well-formed XML - void elements self-close (`<hr />`) and boolean attributes
# expand (`disabled="disabled"`) - so it parses as an XHTML / EPUB content
# document; when false it is HTML5 (`<hr>`, bare booleans). Everything else
# (attribute quoting, `&` `<` `>` `"` escaping) is already XML-clean in both modes.
func renderNode(node as Node, xhtml as bool) {
    match ($node.kind) {
        when Text {
            if ($xhtml) {
                return escapeText(xmlChars($node.text));
            }
            return escapeText($node.text);
        }
        when Raw { return $node.text; }
        when Element {
            if ($node.tag == "#root") {
                # The synthetic root `parse` returns: its children, no wrapper.
                return renderAllMode($node.children, $xhtml);
            }
            def open as string init "<" + renderName($node.tag, "tag") +
                renderAttrs($node.attrs, $xhtml);
            if ($xhtml) {
                checkXmlName($node.tag, "tag");
            }
            if (isVoid($node.tag)) {
                if ($xhtml) {
                    return $open + " />";
                }
                return $open + ">";
            }
            # Collect the pieces and join once. Growing a string with `+` per
            # child is O(output^2), so a node with many children (a paragraph
            # full of links) would otherwise be quadratic in its rendered size.
            def parts as list of string init [$open + ">"];
            def script as bool init $xhtml and
                lists.contains(["script", "style"], strings.lower($node.tag));
            for (def child in $node.children) {
                if ($script and $child.kind == NodeKind.Raw) {
                    $parts[] = xmlScript($child.text);
                } else {
                    $parts[] = renderNode($child, $xhtml);
                }
            }
            $parts[] = "</" + $node.tag + ">";
            return strings.join($parts, "");
        }
    }
}

# xmlScript is the raw text of a `script` / `style` element for XHTML, where it
# is ordinary character data: escaped, unless it is one CDATA section already.
func xmlScript(s as string) as string {
    if (isCdata($s)) {
        return xmlChars($s);
    }
    return escapeText(xmlChars($s));
}

# isCdata reports whether s is exactly one CDATA section, alone or behind the
# script comment that hides its marks (`/*<![CDATA[*/ ... /*]]>*/` or `//`). The
# section ends at the first `]]>`, so nothing else may follow that one.
func isCdata(s as string) as bool {
    def open as regex.Match init regex.find('^\s*(?:/\*|//)?\s*<!\[CDATA\[', $s);
    if ($open.start < 0) {
        return false;
    }
    def end as int init strings.indexOf($s, "]]>", $open.end);
    return $end >= 0 and regex.matches('^\s*(?:\*/)?\s*$', $s[$end + 3..]);
}

# renderAllMode serializes a fragment in either mode.
func renderAllMode(nodes as list of Node, xhtml as bool) {
    def parts as list of string init [];
    for (def n in $nodes) {
        $parts[] = renderNode($n, $xhtml);
    }
    return strings.join($parts, "");
}

/**
 * Serialize a node and its subtree to an HTML5 string. The `#root` node `parse`
 * returns renders as its children, without a wrapper.
 * @param node {Node} the node to render
 * @return {string} the rendered HTML
 * @throws {Error} kind "html" for a tag or attribute name that would break out of the tag; the
 *   message quotes it with control characters escaped
 */
export func render(node as Node) as string {
    return renderNode($node, false);
}

/**
 * Serialize a node and its subtree to a well-formed XHTML string: void elements
 * self-close (`<hr />`) and boolean attributes expand (`disabled="disabled"`), so
 * the output parses as XML - an XHTML / EPUB content document. Identical to
 * `render` otherwise (text and attribute escaping is XML-clean already), the
 * `#root` of `parse` included.
 * @param node {Node} the node to render
 * @return {string} the rendered XHTML
 * @throws {Error} kind "html" for a tag or attribute name that would break out of the tag; the
 *   message quotes it with control characters escaped
 */
export func renderXhtml(node as Node) as string {
    return renderNode($node, true);
}

/**
 * Serialize a list of sibling nodes (a fragment) in order.
 * @param nodes {list of Node} the sibling nodes
 * @return {string} the rendered HTML fragment
 * @throws {Error} kind "html" for a tag or attribute name that would break out of the tag; the
 *   message quotes it with control characters escaped
 */
export func renderAll(nodes as list of Node) as string {
    return renderAllMode($nodes, false);
}

/**
 * Serialize a fragment as well-formed XHTML (see `renderXhtml`).
 * @param nodes {list of Node} the sibling nodes
 * @return {string} the rendered XHTML fragment
 * @throws {Error} kind "html" for a tag or attribute name that would break out of the tag; the
 *   message quotes it with control characters escaped
 */
export func renderAllXhtml(nodes as list of Node) as string {
    return renderAllMode($nodes, true);
}

# ============================================================================
# Parsing (exported) - a tolerant HTML reader.
#
# `parse` produces the SAME `Node` tree the builders above create, so a parsed
# document can be walked (read `.tag` / `.attrs` / `.children` / `.text` directly,
# or query with `get` / `findAll`), edited, and re-rendered with `render` -
# build and parse round-trip through one model. Tolerant by design: void elements,
# self-closing tags, unquoted attributes, mismatched nesting, comments, DOCTYPE,
# and `script` / `style` raw text are handled rather than rejected. A depth and a
# node budget turn a malicious document into a catchable "limit" error.
# ============================================================================

# A Node nests two value levels (the struct and its children list), so the depth
# cap stays under half the interpreter's 1000-level value nesting cap and fires
# first. On jennifer-tiny (64 levels) the interpreter's "limit" fires near 31.
def const MAX_PARSE_DEPTH as int init 256;
def const MAX_PARSE_NODES as int init 200000;

# One start-tag attribute, as readStartTag keeps it: a name (no space, `=`, `>`,
# `/`, quote or `<` - a name with a `<` makes the fast path fall back to
# readStartTag, which drops it), then optionally `=` and a double-quoted, single-quoted or
# unquoted value (groups: name, the `=` part, the three value forms).
def const TAG_ATTR as string init "([^ \t\n\r\\x0c=>/\"'<]+)" +
    "([ \t\n\r\\x0c]*=[ \t\n\r\\x0c]*(?:\"([^\"]*)\"|'([^']*)'|" +
    "([^ \t\n\r\\x0c>\"'][^ \t\n\r\\x0c>]*))?)?";
# What may sit between attributes: spaces and `/` (which marks a self-closing
# tag right before the `>` only).
def const TAG_GAP as string init "^[ \t\n\r\\x0c/]*$";

# The Scan* structs carry a sub-scan's result plus the new cursor, so the
# closure-free parser can thread the scan position through return values.
def struct ScanTag {
    tag as string,
    attrs as list of Attr,
    selfClose as bool,
    i as int
};
def struct ScanEnd {
    tag as string,
    i as int
};

# Flat is one node of the document in source order: an element without its
# children, which are the entries after it up to end (exclusive).
def struct Flat {
    node as Node,
    end as int
};

# Open is an open element: its tag, its entry in the flat list, and for each
# kind of element an end tag may be left out of the level of the innermost one a
# start tag here would close (-1 for none). A new level takes them over from its
# parent, so finding that element needs no walk up the levels.
def struct Open {
    tag as string,
    at as int,
    item as int init -1,
    term as int init -1,
    cell as int init -1,
    row as int init -1,
    option as int init -1
};

# ITEM_SCOPE are the elements that keep a `li`, `dt`, `dd` or `option` around
# them open: HTML's "special" elements but `address`, `div` and `p`.
def const ITEM_SCOPE as map of string to bool init elementSet(
    "applet article aside blockquote body button caption center colgroup dd details dir dl dt" +
        " fieldset figcaption figure footer form frameset h1 h2 h3 h4 h5 h6 head header hgroup" +
        " html iframe li listing main marquee menu nav noembed noframes noscript object ol" +
        " plaintext pre search section select summary table tbody td template textarea tfoot" +
        " th thead title tr ul xmp");
# TABLE_SCOPE are the elements that keep a cell or row around them open.
def const TABLE_SCOPE as map of string to bool init elementSet("html table template");
# CLOSES_PARA are the start tags that end a `p` they directly follow. Inside an
# inline element of the `p` (`<p><a><div>`) they end nothing: that is not a
# left-out end tag, and closing the `p` would cut the link short.
def const CLOSES_PARA as map of string to bool init elementSet(
    "address article aside blockquote center dd details dialog dir div dl dt fieldset" +
        " figcaption figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr li listing main" +
        " menu nav ol p plaintext pre search section summary table ul xmp");

# elementSet is a space-separated list of element names as a set.
func elementSet(names as string) as map of string to bool {
    def out as map of string to bool init {};
    for (def name in strings.split($names, " ")) {
        $out[$name] = true;
    }
    return $out;
}

# openIn is the entry for a new element inside parent, at the given level.
func openIn(parent as Open, tag as string, at as int, level as int) as Open {
    def o as Open init $parent;
    $o.tag = $tag;
    $o.at = $at;
    if (maps.has(ITEM_SCOPE, $tag)) {
        $o.item = -1;
        $o.term = -1;
        $o.option = -1;
    }
    if (maps.has(TABLE_SCOPE, $tag)) {
        $o.cell = -1;
        $o.row = -1;
    }
    match ($tag) {
        when "li" { $o.item = $level; }
        when "dt", "dd" { $o.term = $level; }
        when "td", "th" { $o.cell = $level; }
        when "tr" { $o.row = $level; }
        when "option" { $o.option = $level; }
        else {
        }
    }
    return $o;
}

# impliedEnd is the level of the open element whose left-out end tag the start
# tag `tag` stands for, or -1; everything inside that element ends with it. top
# is the innermost open element, at the given level.
func impliedEnd(top as Open, tag as string, level as int) as int {
    def found as int init -1;
    match ($tag) {
        when "li" { $found = $top.item; }
        when "dt", "dd" { $found = $top.term; }
        when "option", "optgroup" { $found = $top.option; }
        when "td", "th" { $found = $top.cell; }
        when "tr", "thead", "tbody", "tfoot" {
            $found = $top.row;
            if ($found < 0) {
                $found = $top.cell;
            }
        }
        else {
        }
    }
    if ($found < 0 and $top.tag == "p" and maps.has(CLOSES_PARA, $tag)) {
        return $level;
    }
    return $found;
}

# treeOf is the node of flat entry i with its children in place. It returns a
# literal in every case, which the caller stores without copying the subtree.
func treeOf(flat as list of Flat, i as int) as Node {
    def end as int init $flat[$i].end;
    def kids as list of Node init [];
    def k as int init $i + 1;
    while ($k < $end) {
        $kids[] = treeOf($flat, $k);
        $k = $flat[$k].end;
    }
    if (len($kids) == 0) {
        $kids = $flat[$i].node.children; # the raw text of a `script` / `style`
    }
    return Node{
        kind: $flat[$i].node.kind,
        tag: $flat[$i].node.tag,
        attrs: $flat[$i].node.attrs,
        children: $kids,
        text: $flat[$i].node.text
    };
}

# A parsed selector step: a tag name (or "*"), and a 1-based index (0 = all).
def struct Step {
    name as string,
    index as int
};

func isSpace(ch as string) {
    return $ch == " " or $ch == "\t" or $ch == "\n" or $ch == "\r" or $ch == "\u000C";
}

# findLit returns the rune index of the next occurrence of `lit` in src at or
# after `from`, or n (len(src) in runes) if there is none.
func findLit(src as string, n as int, from as int, lit as string) {
    def at as int init strings.indexOf($src, $lit, $from);
    if ($at < 0) {
        return $n;
    }
    return $at;
}

# charAt is the character at rune index i of src (i < len(src)).
func charAt(src as string, i as int) {
    return $src[$i..$i + 1];
}

# findLitCI is the ASCII-case-insensitive variant of findLit, for the raw-text
# element terminator: HTML closes a `<script>` / `<style>` on `</script` /
# `</style` regardless of the end tag's case, so `</SCRIPT>` must close a
# `<script>` just as `</script>` does (otherwise the raw body swallows the rest
# of the document). `lit` starts with "<"; each "<" from `from` on is a
# candidate, and the text there is lowercased to compare (a character that
# lowercases to more than one is never a match, as when compared one by one).
# The match must be followed by a space, `/` or `>`, so `</scripts>` is body
# text, as is a `</script` at the very end of input.
# Returns the rune index of the match, or len(src) if there is none.
func findLitCI(src as string, from as int, lit as string) {
    def ls as string init strings.lower($lit);
    def m as int init len($ls);
    def n as int init len($src);
    def i as int init $from;
    while ($i + $m <= $n) {
        def at as int init strings.indexOf($src, "<", $i);
        if ($at < 0 or $at + $m > $n) {
            return $n;
        }
        if ($at + $m < $n and strings.lower($src[$at..$at + $m]) == $ls and
            endsRawTag(charAt($src, $at + $m))) {
            return $at;
        }
        $i = $at + 1;
    }
    return $n;
}

# endsRawTag reports whether ch may follow `</script` / `</style` in an end tag.
func endsRawTag(ch as string) {
    return isSpace($ch) or $ch == "/" or $ch == ">";
}

func isVoidTag(tag as string) {
    return lists.contains(VOID, $tag);
}

/**
 * Decode the common HTML entities in a string - `&lt;` / `&gt;` / `&quot;` / `&#39;` /
 * `&apos;` / `&amp;` to their characters - the inverse of `escape`. `&amp;` is decoded
 * last, so `&amp;lt;` yields the literal `&lt;`, not `<`. A string with no `&` is
 * returned unchanged.
 *
 * Scope is deliberately the metacharacter entities only: the ones any standard
 * text-context escaper (including this module's `escape` / `escapeAttr`) emits, so a
 * round-trip is exact. It is not a general HTML5 entity decoder - the ~2000 named
 * references for authoring (`&nbsp;` / `&copy;` / `&mdash;` / ...) and numeric refs
 * (`&#8212;`) are out of scope, since decoding those means shipping the full named
 * table plus numeric parsing, not the metacharacter round-trip this serves.
 * @param s {string} the text to decode
 * @return {string} the decoded text
 */
export func unescape(s as string) as string {
    if (not strings.contains($s, "&")) {
        return $s;
    }
    def out as string init strings.replace($s, "&lt;", "<");
    $out = strings.replace($out, "&gt;", ">");
    $out = strings.replace($out, "&quot;", '"');
    $out = strings.replace($out, "&#39;", "'");
    $out = strings.replace($out, "&apos;", "'");
    $out = strings.replace($out, "&amp;", "&");
    return $out;
}

# ENTITIES are the named character references parse decodes: the markup ones,
# all of Latin-1, and the common typographic, Greek and maths names of HTML 4.
# Code points rather than characters, so the table reads the same in any font.
def const ENTITIES as map of string to int init {
    "amp": 38,
    "lt": 60,
    "gt": 62,
    "quot": 34,
    "apos": 39,
    "nbsp": 160,
    "iexcl": 161,
    "cent": 162,
    "pound": 163,
    "curren": 164,
    "yen": 165,
    "brvbar": 166,
    "sect": 167,
    "uml": 168,
    "copy": 169,
    "ordf": 170,
    "laquo": 171,
    "not": 172,
    "shy": 173,
    "reg": 174,
    "macr": 175,
    "deg": 176,
    "plusmn": 177,
    "sup2": 178,
    "sup3": 179,
    "acute": 180,
    "micro": 181,
    "para": 182,
    "middot": 183,
    "cedil": 184,
    "sup1": 185,
    "ordm": 186,
    "raquo": 187,
    "frac14": 188,
    "frac12": 189,
    "frac34": 190,
    "iquest": 191,
    "Agrave": 192,
    "Aacute": 193,
    "Acirc": 194,
    "Atilde": 195,
    "Auml": 196,
    "Aring": 197,
    "AElig": 198,
    "Ccedil": 199,
    "Egrave": 200,
    "Eacute": 201,
    "Ecirc": 202,
    "Euml": 203,
    "Igrave": 204,
    "Iacute": 205,
    "Icirc": 206,
    "Iuml": 207,
    "ETH": 208,
    "Ntilde": 209,
    "Ograve": 210,
    "Oacute": 211,
    "Ocirc": 212,
    "Otilde": 213,
    "Ouml": 214,
    "times": 215,
    "Oslash": 216,
    "Ugrave": 217,
    "Uacute": 218,
    "Ucirc": 219,
    "Uuml": 220,
    "Yacute": 221,
    "THORN": 222,
    "szlig": 223,
    "agrave": 224,
    "aacute": 225,
    "acirc": 226,
    "atilde": 227,
    "auml": 228,
    "aring": 229,
    "aelig": 230,
    "ccedil": 231,
    "egrave": 232,
    "eacute": 233,
    "ecirc": 234,
    "euml": 235,
    "igrave": 236,
    "iacute": 237,
    "icirc": 238,
    "iuml": 239,
    "eth": 240,
    "ntilde": 241,
    "ograve": 242,
    "oacute": 243,
    "ocirc": 244,
    "otilde": 245,
    "ouml": 246,
    "divide": 247,
    "oslash": 248,
    "ugrave": 249,
    "uacute": 250,
    "ucirc": 251,
    "uuml": 252,
    "yacute": 253,
    "thorn": 254,
    "yuml": 255,
    "OElig": 338,
    "oelig": 339,
    "Scaron": 352,
    "scaron": 353,
    "Yuml": 376,
    "fnof": 402,
    "circ": 710,
    "tilde": 732,
    "Alpha": 913,
    "Beta": 914,
    "Gamma": 915,
    "Delta": 916,
    "Epsilon": 917,
    "Zeta": 918,
    "Eta": 919,
    "Theta": 920,
    "Iota": 921,
    "Kappa": 922,
    "Lambda": 923,
    "Mu": 924,
    "Nu": 925,
    "Xi": 926,
    "Omicron": 927,
    "Pi": 928,
    "Rho": 929,
    "Sigma": 931,
    "Tau": 932,
    "Upsilon": 933,
    "Phi": 934,
    "Chi": 935,
    "Psi": 936,
    "Omega": 937,
    "alpha": 945,
    "beta": 946,
    "gamma": 947,
    "delta": 948,
    "epsilon": 949,
    "zeta": 950,
    "eta": 951,
    "theta": 952,
    "iota": 953,
    "kappa": 954,
    "lambda": 955,
    "mu": 956,
    "nu": 957,
    "xi": 958,
    "omicron": 959,
    "pi": 960,
    "rho": 961,
    "sigmaf": 962,
    "sigma": 963,
    "tau": 964,
    "upsilon": 965,
    "phi": 966,
    "chi": 967,
    "psi": 968,
    "omega": 969,
    "ensp": 8194,
    "emsp": 8195,
    "thinsp": 8201,
    "zwnj": 8204,
    "zwj": 8205,
    "lrm": 8206,
    "rlm": 8207,
    "ndash": 8211,
    "mdash": 8212,
    "lsquo": 8216,
    "rsquo": 8217,
    "sbquo": 8218,
    "ldquo": 8220,
    "rdquo": 8221,
    "bdquo": 8222,
    "dagger": 8224,
    "Dagger": 8225,
    "bull": 8226,
    "hellip": 8230,
    "permil": 8240,
    "prime": 8242,
    "Prime": 8243,
    "lsaquo": 8249,
    "rsaquo": 8250,
    "oline": 8254,
    "frasl": 8260,
    "euro": 8364,
    "trade": 8482,
    "larr": 8592,
    "uarr": 8593,
    "rarr": 8594,
    "darr": 8595,
    "harr": 8596,
    "part": 8706,
    "nabla": 8711,
    "isin": 8712,
    "prod": 8719,
    "sum": 8721,
    "minus": 8722,
    "radic": 8730,
    "infin": 8734,
    "cap": 8745,
    "cup": 8746,
    "int": 8747,
    "asymp": 8776,
    "ne": 8800,
    "equiv": 8801,
    "le": 8804,
    "ge": 8805
};

# C1_REMAP is how the HTML tokenizer reads a numeric reference in 0x80 to 0x9F:
# as the windows-1252 character of that byte (`&#150;` is U+2013).
def const C1_REMAP as map of int to int init {
    128: 8364,
    130: 8218,
    131: 402,
    132: 8222,
    133: 8230,
    134: 8224,
    135: 8225,
    136: 710,
    137: 8240,
    138: 352,
    139: 8249,
    140: 338,
    142: 381,
    145: 8216,
    146: 8217,
    147: 8220,
    148: 8221,
    149: 8226,
    150: 8211,
    151: 8212,
    152: 732,
    153: 8482,
    154: 353,
    155: 8250,
    156: 339,
    158: 382,
    159: 376
};

# REF_WINDOW is how far past an `&` decodeRefs looks for a reference: longer
# than any ENTITIES name; a longer digit run is followed by hand.
def const REF_WINDOW as int init 40;
def const CHAR_REF as string init '^&(?:#([0-9]+);?|#[xX]([0-9A-Fa-f]+);?|([A-Za-z][A-Za-z0-9]*);)';

# decodeRefs decodes the character references in parsed text or an attribute
# value the way the HTML tokenizer reads the common ones. A numeric reference
# (`&#233;`, `&#xE9;`, the `;` optional) becomes its character: 0, a surrogate
# or a value past U+10FFFF becomes U+FFFD, and 0x80 to 0x9F map through
# C1_REMAP. A named reference is decoded when ENTITIES has the name and the `;`
# is written. Anything else, an unknown name included, stays as written:
# nothing is refused. One left-to-right pass, so `&amp;lt;` yields `&lt;`.
func decodeRefs(s as string) {
    def at as int init strings.indexOf($s, "&");
    if ($at < 0) {
        return $s;
    }
    def n as int init len($s);
    def parts as list of string init [];
    def pos as int init 0;
    while ($at >= 0) {
        $parts[] = $s[$pos..$at];
        def stop as int init $at + REF_WINDOW;
        if ($stop > $n) {
            $stop = $n;
        }
        def m as regex.Match init regex.find(CHAR_REF, $s[$at..$stop]);
        $pos = $at + 1;
        if ($m.start < 0) {
            $parts[] = "&";
        } elseif (len($m.groups[2]) > 0) {
            if (maps.has(ENTITIES, $m.groups[2])) {
                $parts[] = convert.fromCodepoint(ENTITIES[$m.groups[2]]);
                $pos = $at + $m.end;
            } else {
                $parts[] = "&";
            }
        } else {
            def digits as string init $m.groups[0];
            def radix as int init 10;
            if (len($digits) == 0) {
                $digits = $m.groups[1];
                $radix = 16;
            }
            $pos = $at + $m.end;
            if ($at + $m.end == $stop and $stop < $n) {
                # The digit run fills the window: read the rest of it.
                def more as int init $stop;
                while ($more < $n and isRefDigit(charAt($s, $more), $radix)) {
                    $more = $more + 1;
                }
                $digits = $digits + $s[$stop..$more];
                $pos = $more;
                if ($more < $n and charAt($s, $more) == ";") {
                    $pos = $more + 1;
                }
            }
            $parts[] = convert.fromCodepoint(refCodepoint($digits, $radix));
        }
        $at = strings.indexOf($s, "&", $pos);
    }
    $parts[] = $s[$pos..];
    return strings.join($parts, "");
}

# isRefDigit reports whether ch is a digit of a numeric reference in radix.
func isRefDigit(ch as string, radix as int) {
    if ($radix == 16) {
        return regex.matches('^[0-9A-Fa-f]$', $ch);
    }
    return regex.matches('^[0-9]$', $ch);
}

# refCodepoint is the character a numeric reference's digits stand for, with
# the tokenizer's replacements (see decodeRefs).
func refCodepoint(digits as string, radix as int) {
    def sig as string init regex.replace('^0+', $digits, "");
    if (len($sig) == 0) {
        return 65533;
    }
    if (len($sig) > 8) {
        return 65533;
    }
    def cp as int init convert.toInt($sig, $radix);
    if ($cp > 1114111 or ($cp >= 55296 and $cp <= 57343)) {
        return 65533;
    }
    if (maps.has(C1_REMAP, $cp)) {
        return C1_REMAP[$cp];
    }
    return $cp;
}

# parsedTag is a tag name as parse keeps it: lowercased, and every character
# render would refuse (a quote, `<`, `=`, a control character) replaced by
# U+FFFD, as the HTML tokenizer does with a NUL there.
func parsedTag(name as string) {
    def low as string init strings.lower($name);
    if (regex.matches(RENDER_NAME, $low)) {
        return $low;
    }
    return regex.replace(NAME_CHAR_BAD, $low, "\uFFFD");
}

# readStartTag reads a start tag of src from i (the char after "<"; n is
# len(src)): the tag name, its attributes (quoted, unquoted, or valueless), and
# whether it self-closes.
func readStartTag(src as string, i as int, n as int) {
    def j as int init $i;
    while ($j < $n and
        not (isSpace(charAt($src, $j)) or charAt($src, $j) == ">" or
        charAt($src, $j) == "/")) {
        $j = $j + 1;
    }
    def tag as string init parsedTag($src[$i..$j]);
    def attrs as list of Attr init [];
    def selfClose as bool init false;
    def done as bool init false;
    while ($j < $n and not $done) {
        while ($j < $n and isSpace(charAt($src, $j))) {
            $j = $j + 1;
        }
        def c as string init "";
        if ($j < $n) {
            $c = charAt($src, $j);
        }
        if ($j >= $n) {
            $done = true;
        } elseif ($c == ">") {
            $j = $j + 1;
            $done = true;
        } elseif ($c == "/") {
            $j = $j + 1;
            $selfClose = $j < $n and charAt($src, $j) == ">";
        } else {
            def anStart as int init $j;
            while ($j < $n and
                not (isSpace(charAt($src, $j)) or charAt($src, $j) == "=" or
                charAt($src, $j) == ">" or charAt($src, $j) == "/")) {
                $j = $j + 1;
            }
            def aname as string init strings.lower($src[$anStart..$j]);
            while ($j < $n and isSpace(charAt($src, $j))) {
                $j = $j + 1;
            }
            def avalue as string init "";
            def isBool as bool init true;
            if ($j < $n and charAt($src, $j) == "=") {
                $isBool = false;
                $j = $j + 1;
                while ($j < $n and isSpace(charAt($src, $j))) {
                    $j = $j + 1;
                }
                if ($j < $n and (charAt($src, $j) == '"' or charAt($src, $j) == "'")) {
                    def q as string init charAt($src, $j);
                    $j = $j + 1;
                    def vs as int init $j;
                    while ($j < $n and charAt($src, $j) != $q) {
                        $j = $j + 1;
                    }
                    $avalue = decodeRefs($src[$vs..$j]);
                    if ($j < $n) {
                        $j = $j + 1;
                    }
                } else {
                    def vs2 as int init $j;
                    while ($j < $n and not (isSpace(charAt($src, $j)) or charAt($src, $j) == ">")) {
                        $j = $j + 1;
                    }
                    $avalue = decodeRefs($src[$vs2..$j]);
                }
            }
            # A name render would refuse (a quote, `<`, a control character) is
            # dropped with its value: a quote or `<` there is always an HTML
            # parse error.
            if (len($aname) > 0 and regex.matches(RENDER_NAME, $aname)) {
                $attrs[] = Attr{name: $aname, value: $avalue, boolean: $isBool};
            }
        }
    }
    return ScanTag{tag: $tag, attrs: uniqueAttrs($attrs), selfClose: $selfClose, i: $j};
}

# quickStartTag reads a start tag whose text (after "<", before its ">") is seg,
# with native regex calls instead of readStartTag's rune-by-rune walk; next is
# the index after the ">". It answers only when the attribute pattern accounts
# for every character of seg - then the ">" is the tag's real end and the result
# equals readStartTag's. Otherwise (a quote in a name, a quoted value holding a
# ">", ...) it returns i = -1 and the caller falls back to readStartTag.
func quickStartTag(seg as string, next as int) {
    def head as regex.Match init regex.find("^[^ \t\n\r\\x0c>/]*", $seg);
    def rest as string init $seg[$head.end..];
    def attrs as list of Attr init [];
    def pos as int init 0;
    for (def m in regex.findAll(TAG_ATTR, $rest)) {
        def gap as string init $rest[$pos..$m.start];
        if (not regex.matches(TAG_GAP, $gap)) {
            return ScanTag{tag: "", attrs: [], selfClose: false, i: -1};
        }
        def g as list of string init $m.groups;
        def aname as string init strings.lower($g[0]);
        if (regex.matches(RENDER_NAME, $aname)) {
            $attrs[] = Attr{
                name: $aname,
                value: decodeRefs($g[2] + $g[3] + $g[4]),
                boolean: len($g[1]) == 0
            };
        }
        $pos = $m.end;
    }
    def tailGap as string init $rest[$pos..];
    if (not regex.matches(TAG_GAP, $tailGap)) {
        return ScanTag{tag: "", attrs: [], selfClose: false, i: -1};
    }
    return ScanTag{
        tag: parsedTag($head.text),
        attrs: uniqueAttrs($attrs),
        selfClose: strings.endsWith($tailGap, "/"),
        i: $next
    };
}

/**
 * Parse an HTML string into a `Node` tree. The result is a synthetic `#root`
 * element whose `children` are the document's top-level nodes; walk it with
 * `.children` / `get` / `findAll`, and re-serialize any node with `render`.
 * Tolerant of real-world HTML (void / self-closing tags, unquoted attributes,
 * mismatched nesting, comments, DOCTYPE, `script` / `style` raw text). An end
 * tag HTML lets a document leave out (`li`, `dt`, `dd`, `p`, `td`, `th`, `tr`,
 * `option`) is implied by the start tag that ends the element, so `<li>a<li>b`
 * is two items.
 * Character references in text and attribute values are decoded: numeric ones,
 * and the named ones of Latin-1, the markup set and the common typographic,
 * Greek and maths names (with their `;`); an unknown one stays as written. So
 * `render(parse(x))` keeps the document's text but writes a character such as
 * U+00A0 itself, not as `&nbsp;`. A tag name character render would refuse
 * becomes U+FFFD and an attribute with such a name is dropped, so the tree
 * always renders.
 * @param src {string} the HTML source
 * @return {Node} the `#root` element containing the parsed top-level nodes
 * @throws {Error} kind "limit" if the document exceeds the depth or node budget
 */
export func parse(src as string) as Node {
    # The tokenizer works on rune positions in src: a text run, a tag's extent
    # and a comment's end are found with strings.indexOf from the current
    # position, and every piece is a slice of src. The scan only moves forward,
    # so the interpreter's rune cursor makes each position step cheap on
    # non-ASCII text too, and no per-character copy of the source is made.
    def n as int init len($src);
    # The nodes are kept flat, in source order, while the document is read; an
    # element's entry gets its end when it closes, and treeOf nests them once.
    # `open` holds the open elements, `#root` at level 0, and `sp` their number:
    # it is never cut, a level is written again.
    def flat as list of Flat init [
        Flat{
            node: Node{kind: NodeKind.Element, tag: "#root", attrs: [], children: [], text: ""},
            end: 0
        }
    ];
    def open as list of Open init [Open{tag: "#root", at: 0}];
    def sp as int init 1;
    # How many open elements have a tag: an end tag that closes none of them
    # needs no walk up the levels.
    def openTags as map of string to int init {};
    def budget as int init 0;
    # The next `-->` and `--!>` found so far (n for none left): searched again
    # only once the scan has passed them, or each comment would walk the rest.
    def endA as int init -1;
    def endB as int init -1;
    def i as int init 0;
    while ($i < $n) {
        # c2 is the character after a "<" at i ("" for any other character).
        def c2 as string init "";
        if ($i + 1 < $n and charAt($src, $i) == "<") {
            $c2 = charAt($src, $i + 1);
        }
        if ($c2 == "!" and $i + 3 < $n and $src[$i + 2..$i + 4] == "--") {
            # `<!-->` and `<!--->` are empty comments; any other runs to `-->`
            # or `--!>`, whichever comes first, or to the end of input.
            if ($i + 4 < $n and charAt($src, $i + 4) == ">") {
                $i = $i + 5;
            } elseif ($i + 5 < $n and $src[$i + 4..$i + 6] == "->") {
                $i = $i + 6;
            } else {
                if ($endA < $i + 4) {
                    $endA = findLit($src, $n, $i + 4, "-->");
                }
                if ($endB < $i + 4) {
                    $endB = findLit($src, $n, $i + 4, "--!>");
                }
                if ($endA <= $endB) {
                    $i = $endA + 3;
                } else {
                    $i = $endB + 4;
                }
                if ($i > $n) {
                    $i = $n;
                }
            }
        } elseif ($c2 == "!" or $c2 == "?") {
            # A DOCTYPE, or what HTML reads as a comment (an XML prologue).
            $i = findLit($src, $n, $i + 2, ">");
            if ($i < $n) {
                $i = $i + 1;
            }
        } elseif ($c2 == "/" and $i + 2 < $n) {
            # `</` then a letter is an end tag: its name runs to a space, `/`
            # or `>`, and the tag to the next ">" (or the end of input). `</>`
            # and `</` then anything else (a bogus comment) close nothing.
            def gEnd as int init findLit($src, $n, $i + 2, ">");
            def et as ScanEnd init ScanEnd{tag: "", i: $gEnd};
            if (regex.matches('^[A-Za-z]$', charAt($src, $i + 2))) {
                $et.tag = parsedTag(regex.find('^[^ \t\n\r\x0c/]*', $src[$i + 2..$gEnd]).text);
            }
            if ($gEnd < $n) {
                $et.i = $gEnd + 1;
            }
            $i = $et.i;
            # Close the nearest open element matching the end tag; mismatched
            # nesting is tolerated by closing every open element inside it
            # too, and an end tag with no open match is ignored. #root
            # (index 0) is never closed by a name.
            def target as int init -1;
            if ($et.tag != "" and maps.has($openTags, $et.tag) and $openTags[$et.tag] > 0) {
                def k as int init $sp - 1;
                while ($k >= 1) {
                    if ($open[$k].tag == $et.tag) {
                        $target = $k;
                        $k = 0;
                    } else {
                        $k = $k - 1;
                    }
                }
            }
            while ($target >= 0 and $sp > $target) {
                $sp = $sp - 1;
                $flat[$open[$sp].at].end = len($flat);
                $openTags[$open[$sp].tag] = $openTags[$open[$sp].tag] - 1;
            }
        } elseif ($c2 != "" and validName($c2)) {
            # The tag's text runs to the next ">"; quickStartTag reads it unless
            # a ">" inside a quoted value means the walk must find the real end.
            def gt as int init strings.indexOf($src, ">", $i + 1);
            def st as ScanTag init ScanTag{tag: "", attrs: [], selfClose: false, i: -1};
            if ($gt >= 0) {
                $st = quickStartTag($src[$i + 1..$gt], $gt + 1);
            }
            if ($st.i < 0) {
                $st = readStartTag($src, $i + 1, $n);
            }
            $i = $st.i;
            $budget = $budget + 1;
            if ($budget > MAX_PARSE_NODES) {
                throw Error{kind: "limit", message: "html: document exceeds the node budget"};
            }
            # A start tag may end an element whose end tag was left out.
            def implied as int init impliedEnd($open[$sp - 1], $st.tag, $sp - 1);
            while ($implied >= 0 and $sp > $implied) {
                $sp = $sp - 1;
                $flat[$open[$sp].at].end = len($flat);
                $openTags[$open[$sp].tag] = $openTags[$open[$sp].tag] - 1;
            }
            if ($st.selfClose or isVoidTag($st.tag)) {
                def leaf as Node init Node{
                    kind: NodeKind.Element,
                    tag: $st.tag,
                    attrs: $st.attrs,
                    children: [],
                    text: ""
                };
                $flat[] = Flat{node: $leaf, end: len($flat) + 1};
            } elseif ($st.tag == "script" or $st.tag == "style") {
                def close as string init "</" + $st.tag;
                def end as int init findLitCI($src, $i, $close);
                def body as list of Node init [];
                def rawText as string init $src[$i..$end];
                if (len($rawText) > 0) {
                    $body[] = Node{
                        kind: NodeKind.Raw,
                        tag: "",
                        attrs: [],
                        children: [],
                        text: $rawText
                    };
                }
                def se as Node init Node{
                    kind: NodeKind.Element,
                    tag: $st.tag,
                    attrs: $st.attrs,
                    children: $body,
                    text: ""
                };
                $flat[] = Flat{node: $se, end: len($flat) + 1};
                $i = findLit($src, $n, $end, ">");
                if ($i < $n) {
                    $i = $i + 1;
                }
            } else {
                if ($sp + 1 > MAX_PARSE_DEPTH) {
                    throw Error{kind: "limit", message: "html: document exceeds the nesting depth"};
                }
                def level as Open init openIn($open[$sp - 1], $st.tag, len($flat), $sp);
                if ($sp < len($open)) {
                    $open[$sp] = $level;
                } else {
                    $open[] = $level;
                }
                $flat[] = Flat{
                    node: Node{
                        kind: NodeKind.Element,
                        tag: $st.tag,
                        attrs: $st.attrs,
                        children: [],
                        text: ""
                    },
                    end: 0
                };
                $sp = $sp + 1;
                if (maps.has($openTags, $st.tag)) {
                    $openTags[$st.tag] = $openTags[$st.tag] + 1;
                } else {
                    $openTags[$st.tag] = 1;
                }
            }
        } else {
            # A text run ends at the next "<" (or EOF).
            def j as int init findLit($src, $n, $i, "<");
            def content as string init $src[$i..$j];
            if ($j == $i) {
                # a stray "<" that begins no tag: consume it as text
                $content = "<";
                $i = $i + 1;
            } else {
                $i = $j;
            }
            if (len($content) > 0) {
                $budget = $budget + 1;
                if ($budget > MAX_PARSE_NODES) {
                    throw Error{kind: "limit", message: "html: document exceeds the node budget"};
                }
                def tnode as Node init Node{
                    kind: NodeKind.Text,
                    tag: "",
                    attrs: [],
                    children: [],
                    text: decodeRefs($content)
                };
                $flat[] = Flat{node: $tnode, end: len($flat) + 1};
            }
        }
    }
    # What is still open ends with the input, `#root` last.
    while ($sp > 0) {
        $sp = $sp - 1;
        $flat[$open[$sp].at].end = len($flat);
    }
    return treeOf($flat, 0);
}

# --- node queries (exported) --------------------------------------------------

/**
 * The value of an element's attribute by name, or `""` if it has no such
 * attribute. (Read `.attrs` directly for the full list.)
 * @param node {Node} the element node
 * @param name {string} the attribute name
 * @return {string} the attribute value, or ""
 */
export func attrOf(node as Node, name as string) as string {
    for (def a in $node.attrs) {
        if ($a.name == $name) {
            return $a.value;
        }
    }
    return "";
}

/**
 * Whether an element has an attribute by name (including a valueless boolean one).
 * @param node {Node} the element node
 * @param name {string} the attribute name
 * @return {bool} true if present
 */
export func hasAttr(node as Node, name as string) as bool {
    for (def a in $node.attrs) {
        if ($a.name == $name) {
            return true;
        }
    }
    return false;
}

# parseSteps splits an XPath-ish selector ("body/ul/li[2]") into steps. Spaces
# around a step are ignored; an index must be written `[k]` with k a decimal
# integer of 1 or more and nothing else between the brackets (no sign, no
# spaces), and any other `[` / `]` in a step is an error, so a typo cannot widen
# the match to every child. So is an empty step between two `/` (XPath's `//`).
func parseSteps(selector as string) {
    def steps as list of Step init [];
    def raws as list of string init strings.split($selector, "/");
    for (def k in 0..len($raws)) {
        def s as string init strings.trim($raws[$k]);
        if ($s == "" and $k > 0 and $k < len($raws) - 1) {
            throw Error{
                kind: "html",
                message: "html: empty step in selector " + quotedName($selector) +
                    " (a step matches direct children; there is no // for any depth)"
            };
        }
        if (len($s) > 0) {
            def name as string init $s;
            def idx as int init 0;
            if (strings.contains($s, "[") or strings.contains($s, "]")) {
                def m as regex.Match init regex.find('^([^\[\]]+)\[([1-9][0-9]{0,17})\]$', $s);
                if ($m.start < 0) {
                    throw Error{
                        kind: "html",
                        message: "html: bad selector step " + quotedName($s) +
                            " (an index is [k] with k an integer of 1 or more)"
                    };
                }
                $name = $m.groups[0];
                $idx = convert.toInt($m.groups[1]);
            }
            $steps[] = Step{name: strings.lower($name), index: $idx};
        }
    }
    return $steps;
}

/**
 * Every element matching an XPath-ish `selector` relative to `node`: `/`-separated
 * steps, each a tag name, `*` (any element), or `name[k]` (the k-th such child,
 * 1-based). Steps match **direct element children**; text nodes are skipped.
 * Spaces around a step are ignored; `k` is a decimal integer of 1 or more with
 * nothing else inside the brackets.
 * @param node {Node} the node to search under
 * @param selector {string} the selector path (e.g. "body/ul/li")
 * @return {list of Node} the matching element nodes (empty if none)
 * @throws {Error} kind "html" for a step with a malformed index (`li[0]`, `li[x]`, `li[ 2 ]`)
 *   or an empty step (`ul//li`, `//li`)
 */
export func findAll(node as Node, selector as string) as list of Node {
    def frontier as list of Node init [$node];
    for (def step in parseSteps($selector)) {
        def next as list of Node init [];
        for (def parent in $frontier) {
            def matchNum as int init 0;
            for (def child in $parent.children) {
                def isEl as bool init $child.kind == NodeKind.Element;
                if ($isEl and
                    ($step.name == "*" or $child.tag == $step.name or
                    strings.lower($child.tag) == $step.name)) {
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
 * The first element matching `selector` (see `findAll`), or an empty element node
 * (`.tag == ""`) if there is no match.
 * @param node {Node} the node to search under
 * @param selector {string} the selector path
 * @return {Node} the first match, or an empty element node
 * @throws {Error} kind "html" for a step with a malformed index (see `findAll`)
 */
export func get(node as Node, selector as string) as Node {
    def all as list of Node init findAll($node, $selector);
    if (len($all) > 0) {
        return $all[0];
    }
    return Node{kind: NodeKind.Element, tag: "", attrs: [], children: [], text: ""};
}

/**
 * Whether any element matches `selector` (see `findAll`).
 * @param node {Node} the node to search under
 * @param selector {string} the selector path
 * @return {bool} true if at least one element matches
 * @throws {Error} kind "html" for a step with a malformed index (see `findAll`)
 */
export func has(node as Node, selector as string) as bool {
    return len(findAll($node, $selector)) > 0;
}
