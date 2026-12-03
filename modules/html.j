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
# live event handler - so both constructors reject it (OM-011).
func validName(s as string) {
    return regex.matches('^[A-Za-z][A-Za-z0-9-]*$', $s);
}

# RENDER_NAME is what render accepts as a tag or attribute name: anything that
# cannot end the name early or break out of the tag (whitespace, a quote, `<`,
# `>`, `/`, `=`, a control character). The constructors enforce the stricter
# validName; this is the backstop for a Node / Attr built as a struct literal or
# read by `parse` (which keeps names such as Vue's `@click`).
def const RENDER_NAME as string init "^[^\\s\"'<>/=\\x00-\\x1f\\x7f]+$";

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
    # is O(n) - the old substring-per-char recount plus `+=` concat was O(n^2).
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
# rather than the bare HTML5 name.
func renderAttrs(attrs as list of Attr, xhtml as bool) {
    def parts as list of string init [];
    for (def a in $attrs) {
        def name as string init renderName($a.name, "attribute");
        if ($a.boolean) {
            if ($xhtml) {
                $parts[] = " " + $name + "=\"" + $name + "\"";
            } else {
                $parts[] = " " + $name;
            }
        } else {
            $parts[] = " " + $name + "=\"" + escapeAttr($a.value) + "\"";
        }
    }
    return strings.join($parts, "");
}

# renderNode serializes a node and its subtree. When `xhtml` is true the output
# is well-formed XML - void elements self-close (`<hr />`) and boolean attributes
# expand (`disabled="disabled"`) - so it parses as an XHTML / EPUB content
# document; when false it is HTML5 (`<hr>`, bare booleans). Everything else
# (attribute quoting, `&` `<` `>` `"` escaping) is already XML-clean in both modes.
func renderNode(node as Node, xhtml as bool) {
    match ($node.kind) {
        when Text { return escapeText($node.text); }
        when Raw { return $node.text; }
        when Element {
            if ($node.tag == "#root") {
                # The synthetic root `parse` returns: its children, no wrapper.
                return renderAllMode($node.children, $xhtml);
            }
            def open as string init "<" + renderName($node.tag, "tag") +
                renderAttrs($node.attrs, $xhtml);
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
            for (def child in $node.children) {
                $parts[] = renderNode($child, $xhtml);
            }
            $parts[] = "</" + $node.tag + ">";
            return strings.join($parts, "");
        }
    }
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
def const TAG_ATTR as string init "([^ \t\n\r=>/\"'<]+)" +
    "([ \t\n\r]*=[ \t\n\r]*(?:\"([^\"]*)\"|'([^']*)'|([^ \t\n\r>\"'][^ \t\n\r>]*))?)?";
# What may sit between attributes: spaces and `/` (which marks a self-closing tag).
def const TAG_GAP as string init "^[ \t\n\r/]*$";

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

# A parsed selector step: a tag name (or "*"), and a 1-based index (0 = all).
def struct Step {
    name as string,
    index as int
};

func isSpace(ch as string) {
    return $ch == " " or $ch == "\t" or $ch == "\n" or $ch == "\r";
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
        if (strings.lower($src[$at..$at + $m]) == $ls) {
            return $at;
        }
        $i = $at + 1;
    }
    return $n;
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

func failParse(msg as string) {
    throw Error{kind: "html", message: "html: " + $msg};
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
    def tag as string init strings.lower($src[$i..$j]);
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
            $selfClose = true;
            $j = $j + 1;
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
                    $avalue = unescape($src[$vs..$j]);
                    if ($j < $n) {
                        $j = $j + 1;
                    }
                } else {
                    def vs2 as int init $j;
                    while ($j < $n and not (isSpace(charAt($src, $j)) or charAt($src, $j) == ">")) {
                        $j = $j + 1;
                    }
                    $avalue = unescape($src[$vs2..$j]);
                }
            }
            # A quote or `<` in a name is always a parse error (HTML), and render
            # would refuse the name, so such an attribute is dropped.
            if (len($aname) > 0 and not strings.contains($aname, '"') and
                not strings.contains($aname, "'") and not strings.contains($aname, "<")) {
                $attrs[] = Attr{name: $aname, value: $avalue, boolean: $isBool};
            }
        }
    }
    return ScanTag{tag: $tag, attrs: $attrs, selfClose: $selfClose, i: $j};
}

# quickStartTag reads a start tag whose text (after "<", before its ">") is seg,
# with native regex calls instead of readStartTag's rune-by-rune walk; next is
# the index after the ">". It answers only when the attribute pattern accounts
# for every character of seg - then the ">" is the tag's real end and the result
# equals readStartTag's. Otherwise (a quote in a name, a quoted value holding a
# ">", ...) it returns i = -1 and the caller falls back to readStartTag.
func quickStartTag(seg as string, next as int) {
    def head as regex.Match init regex.find("^[^ \t\n\r>/]*", $seg);
    def rest as string init $seg[$head.end..];
    def attrs as list of Attr init [];
    def selfClose as bool init false;
    def pos as int init 0;
    for (def m in regex.findAll(TAG_ATTR, $rest)) {
        def gap as string init $rest[$pos..$m.start];
        if (not regex.matches(TAG_GAP, $gap)) {
            return ScanTag{tag: "", attrs: [], selfClose: false, i: -1};
        }
        if (strings.contains($gap, "/")) {
            $selfClose = true;
        }
        def g as list of string init $m.groups;
        $attrs[] = Attr{
            name: strings.lower($g[0]),
            value: unescape($g[2] + $g[3] + $g[4]),
            boolean: len($g[1]) == 0
        };
        $pos = $m.end;
    }
    def tailGap as string init $rest[$pos..];
    if (not regex.matches(TAG_GAP, $tailGap)) {
        return ScanTag{tag: "", attrs: [], selfClose: false, i: -1};
    }
    if (strings.contains($tailGap, "/")) {
        $selfClose = true;
    }
    return ScanTag{tag: strings.lower($head.text), attrs: $attrs, selfClose: $selfClose, i: $next};
}

/**
 * Parse an HTML string into a `Node` tree. The result is a synthetic `#root`
 * element whose `children` are the document's top-level nodes; walk it with
 * `.children` / `get` / `findAll`, and re-serialize any node with `render`.
 * Tolerant of real-world HTML (void / self-closing tags, unquoted attributes,
 * mismatched nesting, comments, DOCTYPE, `script` / `style` raw text).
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
    # The tree is built with a flat sibling buffer, not a stack of Frames whose
    # children lists were re-copied on every append. A value-semantic
    # `$stack[top] = appendChild(...)` copied the whole growing subtree per
    # sibling, so N siblings under one parent cost O(N^2). Here `output` is a flat
    # top-level list of completed sibling nodes - a leaf / closed-child append is
    # O(1) - and each open element records where its children begin (`baseStack`).
    # On close, that element's children are lifted out of `output` as one window
    # and folded into a single node, so every node is copied into its parent
    # exactly once (O(total nodes), vs the old O(siblings^2)). `outLen` is a
    # logical top: nothing is ever physically truncated (a `lists.slice` would copy
    # the kept prefix and its subtrees), so push / pop / close stay O(1) amortised.
    # The ancestor stacks (tag / attrs / base) are indexed by `sp` and never
    # sliced for the same reason. A `#root` sentinel sits at depth 0 so the close
    # path also produces the document node.
    def output as list of Node init [];
    def outLen as int init 0;
    def tagStack as list of string init [];
    def attrStack as list of list of Attr init [];
    def baseStack as list of int init [];
    $tagStack[] = "#root";
    $attrStack[] = [];
    $baseStack[] = 0;
    def sp as int init 1;
    def budget as int init 0;
    def i as int init 0;
    while ($i < $n) {
        # c2 is the character after a "<" at i ("" for any other character).
        def c2 as string init "";
        if ($i + 1 < $n and charAt($src, $i) == "<") {
            $c2 = charAt($src, $i + 1);
        }
        if ($c2 == "!" and $i + 3 < $n and $src[$i + 2..$i + 4] == "--") {
            $i = findLit($src, $n, $i + 4, "-->");
            if ($i < $n) {
                $i = $i + 3;
            }
        } elseif ($c2 == "!") {
            $i = findLit($src, $n, $i + 2, ">");
            if ($i < $n) {
                $i = $i + 1;
            }
        } elseif ($c2 == "/") {
            # An end tag runs to the next ">" (or the end of input).
            def gEnd as int init findLit($src, $n, $i + 2, ">");
            def et as ScanEnd init ScanEnd{
                tag: strings.lower(strings.trim($src[$i + 2..$gEnd])),
                i: $gEnd
            };
            if ($gEnd < $n) {
                $et.i = $gEnd + 1;
            }
            $i = $et.i;
            # Close the nearest open element matching the end tag; mismatched
            # nesting is tolerated by folding every open element above the match
            # closed too, and an end tag with no open match is ignored. #root
            # (index 0) is never closed by a name.
            def target as int init -1;
            if ($et.tag == "") {
                if ($sp > 1) {
                    $target = $sp - 1;
                }
            } else {
                def k as int init $sp - 1;
                while ($k >= 1) {
                    if ($tagStack[$k] == $et.tag) {
                        $target = $k;
                        $k = 0;
                    } else {
                        $k = $k - 1;
                    }
                }
            }
            while ($target >= 0 and $sp > $target) {
                $sp = $sp - 1;
                def base as int init $baseStack[$sp];
                def kids as list of Node init $output[$base..$outLen];
                $outLen = $base;
                def elem as Node init Node{
                    kind: NodeKind.Element,
                    tag: $tagStack[$sp],
                    attrs: $attrStack[$sp],
                    children: $kids,
                    text: ""
                };
                if ($outLen < len($output)) {
                    $output[$outLen] = $elem;
                } else {
                    $output[] = $elem;
                }
                $outLen = $outLen + 1;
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
            if ($st.selfClose or isVoidTag($st.tag)) {
                def leaf as Node init Node{
                    kind: NodeKind.Element,
                    tag: $st.tag,
                    attrs: $st.attrs,
                    children: [],
                    text: ""
                };
                if ($outLen < len($output)) {
                    $output[$outLen] = $leaf;
                } else {
                    $output[] = $leaf;
                }
                $outLen = $outLen + 1;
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
                if ($outLen < len($output)) {
                    $output[$outLen] = $se;
                } else {
                    $output[] = $se;
                }
                $outLen = $outLen + 1;
                $i = findLit($src, $n, $end, ">");
                if ($i < $n) {
                    $i = $i + 1;
                }
            } else {
                if ($sp + 1 > MAX_PARSE_DEPTH) {
                    throw Error{kind: "limit", message: "html: document exceeds the nesting depth"};
                }
                if ($sp < len($tagStack)) {
                    $tagStack[$sp] = $st.tag;
                    $attrStack[$sp] = $st.attrs;
                    $baseStack[$sp] = $outLen;
                } else {
                    $tagStack[] = $st.tag;
                    $attrStack[] = $st.attrs;
                    $baseStack[] = $outLen;
                }
                $sp = $sp + 1;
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
                    text: unescape($content)
                };
                if ($outLen < len($output)) {
                    $output[$outLen] = $tnode;
                } else {
                    $output[] = $tnode;
                }
                $outLen = $outLen + 1;
            }
        }
    }
    # EOF: fold every still-open element closed (innermost first), including the
    # #root sentinel, whose folded node is the document root. Mirrors the close
    # loop above (no shared helper, since it would copy the whole output buffer).
    while ($sp > 0) {
        $sp = $sp - 1;
        def base as int init $baseStack[$sp];
        def kids as list of Node init $output[$base..$outLen];
        $outLen = $base;
        def elem as Node init Node{
            kind: NodeKind.Element,
            tag: $tagStack[$sp],
            attrs: $attrStack[$sp],
            children: $kids,
            text: ""
        };
        if ($outLen < len($output)) {
            $output[$outLen] = $elem;
        } else {
            $output[] = $elem;
        }
        $outLen = $outLen + 1;
    }
    return $output[0];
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

# parseSteps splits an XPath-ish selector ("body/ul/li[2]") into steps.
func parseSteps(selector as string) {
    def steps as list of Step init [];
    for (def raw in strings.split($selector, "/")) {
        def s as string init strings.trim($raw);
        if (len($s) > 0) {
            def name as string init $s;
            def idx as int init 0;
            def lb as int init strings.indexOf($s, "[");
            if ($lb >= 0 and strings.endsWith($s, "]")) {
                $name = $s[..$lb];
                def inner as string init $s[$lb + 1..len($s) - 1];
                try {
                    $idx = convert.toInt($inner);
                } catch (e) {
                    $idx = 0;
                }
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
 * @param node {Node} the node to search under
 * @param selector {string} the selector path (e.g. "body/ul/li")
 * @return {list of Node} the matching element nodes (empty if none)
 */
export func findAll(node as Node, selector as string) as list of Node {
    def frontier as list of Node init [$node];
    for (def step in parseSteps($selector)) {
        def next as list of Node init [];
        for (def parent in $frontier) {
            def matchNum as int init 0;
            for (def child in $parent.children) {
                def isEl as bool init $child.kind == NodeKind.Element;
                if ($isEl and ($step.name == "*" or $child.tag == $step.name)) {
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
 */
export func has(node as Node, selector as string) as bool {
    return len(findAll($node, $selector)) > 0;
}
