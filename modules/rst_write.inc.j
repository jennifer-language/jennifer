# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# rst_write.inc.j - the reStructuredText writer (`write`, M31.5). Included
# (textual splice) into rst.j; it declares no `use` of its own and relies on
# the includer's imports and helpers (`parse`, `slugOf`, `classNames`,
# `enumText`, `LINK_RE`, `START_PRECEDERS`, `END_FOLLOWERS`, `OPENERS`,
# `CLOSERS`, `ADMONITIONS`, `ADORNMENT`, `ENUM_RE`, `ENUM_PARENS_RE`). Private
# to the rst module but for its exported names.
#
# reST inline markup does not nest and is recognised by its context, so every
# styled run, literal, role and reference is checked to hold plain text, and an
# escaped space (`\ `, which reads as nothing) goes where a start- or
# end-string would otherwise not be one. Section titles exist only at the top
# level, their levels follow from the order adornment styles first appear, and
# a lone title (and subtitle) become the document's title: the writer keeps to
# that, and reads its output back to check it.
# lint-disable-file: L201

# The state of a write, passed down by value.
def struct RwCtx {
    refuse as bool,
    where as string,
    width as int,
    bullet as string,
    chars as string,
    subtitle as bool,
    hook as func(doctree.Node) as string
};

# The default adornment of each section level (the title's first; a subtitle
# takes the second and pushes the rest down one).
def const RW_CHARS as string init "=-~^\"'+";
# The marker of a place where a paragraph may wrap (see markdown's writer).
def const RW_BREAK as string init "";

func rwLose(ctx as RwCtx, at as string, msg as string) {
    if ($ctx.refuse) {
        throw Error{
            kind: "doctree",
            message: $ctx.where + ": " + $at + ": " + $msg + " (onLoss \"refuse\")"
        };
    }
}

# rwArticle is a kind with its article: "an emphasis", "a strong".
func rwArticle(kind as string) as string {
    if (strings.contains("aeiou", $kind[..1])) {
        return "an " + $kind;
    }
    return "a " + $kind;
}

func rwFirst(s as string) as string {
    if ($s == "") {
        return "";
    }
    return $s[..1];
}

func rwLast(s as string) as string {
    if ($s == "") {
        return "";
    }
    return $s[len($s) - 1..];
}

func rwIsSpace(c as string) as bool {
    return regex.matches('^[\t\n\x0b\f\r\x{85}\pZ]$', $c);
}

# rwTextOk is "" when text can be written in reST, else why not: line ends,
# tabs and form feeds are rewritten by the reader, and a URL or an email
# address in text becomes a link.
func rwTextProblem(s as string) as string {
    if (regex.matches('[\t\n\x0b\f\r]', $s)) {
        return "reST text cannot hold a line end, tab or form feed";
    }
    if (strings.contains($s, RW_BREAK)) {
        return "reST text cannot hold U+E000";
    }
    if ((strings.contains($s, ":") or strings.contains($s, "@")) and regex.matches(LINK_RE, $s)) {
        return "rst reads a URL or email address in text as a link";
    }
    return "";
}

# rwText writes text: backslash, `*`, backtick, `_` and `|` are escaped, a
# single space between two words is a wrap marker.
func rwText(s as string, term as bool) as string {
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def out as list of string init [];
    for (def k in 0..$n) {
        def c as string init $cs[$k];
        if ($c == "\\" or $c == "*" or $c == "`" or $c == "_" or $c == "|" or
            ($term and $c == ":")) {
            $out[] = "\\" + $c;
        } elseif ($c == " " and $k > 0 and $k + 1 < $n and $cs[$k - 1] != " " and
            regex.matches('^[\pL\pN]$', $cs[$k + 1])) {
            $out[] = RW_BREAK;
        } else {
            $out[] = $c;
        }
    }
    return strings.join($out, "");
}

# rwEscape escapes markup content that is read with its escapes applied.
func rwEscape(s as string) as string {
    return strings.replace(
        strings.replace(strings.replace($s, "\\", "\\\\"), "`", "\\`"),
        "*",
        "\\*");
}

# rwPlain is the text of a node holding one text node (or none), or false in
# `ok`: reST markup does not nest.
def struct RwPlain {
    ok as bool,
    text as string
};

func rwPlain(n as doctree.Node) as RwPlain {
    if (len($n.children) == 0) {
        return RwPlain{ok: true, text: ""};
    }
    if (len($n.children) == 1 and $n.children[0].kind == "text" and
        len($n.children[0].attrs) == 0) {
        return RwPlain{ok: true, text: $n.children[0].text};
    }
    return RwPlain{ok: false, text: ""};
}

# rwContentOk reports whether text can sit between a start- and an end-string:
# not empty, no white space at either end, and writable at all.
func rwContentOk(s as string) as bool {
    return $s != "" and not rwIsSpace(rwFirst($s)) and not rwIsSpace(rwLast($s)) and
        not regex.matches('[\t\n\x0b\f\r]', $s);
}

# rwStartOk reports whether markup may start after `prev` with `first` the
# first character of its content.
func rwStartOk(prev as string, first as string) as bool {
    if ($prev == "" or $prev == " ") {
        return true;
    }
    if (not strings.contains(START_PRECEDERS, $prev)) {
        return false;
    }
    def o as int init strings.indexOf(OPENERS, $prev);
    return $o < 0 or strings.indexOf(CLOSERS, $first) != $o;
}

# rwEndOk reports whether markup may end before `next`.
func rwEndOk(next as string) as bool {
    return $next == "" or $next == " " or strings.contains(END_FOLLOWERS, $next);
}

# rwWrapped puts markup between escaped spaces where its context needs them.
func rwWrapped(markup as string, first as string, prev as string, next as string) as string {
    def out as string init $markup;
    if (not rwStartOk($prev, $first)) {
        $out = "\\ " + $out;
    }
    if (not rwEndOk($next)) {
        $out = $out + "\\ ";
    }
    return $out;
}

# rwEdgeOf is the character the written form of `n` starts with, as far as
# an end-string before it cares: text its own first character, markup the
# escaped space or start-string it opens with.
func rwEdgeOf(n as doctree.Node) as string {
    if ($n.kind == "text") {
        return rwFirst(rwText($n.text, false));
    }
    return "\\";
}

func rwInlines(ns as list of doctree.Node, ctx as RwCtx, at as string, term as bool) as string {
    def out as list of string init [];
    def last as string init "";
    def n as int init len($ns);
    for (def k in 0..$n) {
        def next as string init "";
        if ($k + 1 < $n) {
            $next = rwEdgeOf($ns[$k + 1]);
        }
        def piece as string init rwInline(
            $ns[$k],
            $ctx,
            $last,
            $next,
            $at + "/children/{$k}",
            $term);
        if ($piece != "") {
            $out[] = $piece;
            $last = rwLast($piece);
        }
    }
    return strings.join($out, "");
}

# rwRole writes interpreted text with a role (`:name:` and backticks).
func rwRole(name as string, content as string, prev as string, next as string) as string {
    return rwWrapped(":" + $name + ":`" + rwEscape($content) + "`", ":", $prev, $next);
}

func rwInline(
    n as doctree.Node,
    ctx as RwCtx,
    prev as string,
    next as string,
    at as string,
    term as bool) as string {
    if ($n.kind == "text") {
        def p as string init rwTextProblem($n.text);
        if ($p != "") {
            rwLose($ctx, $at, $p);
            return "";
        }
        return rwText($n.text, $term);
    }
    if ($n.kind == "span" and doctree.extensionName($n) != "" and $ctx.hook != null) {
        def f as func(doctree.Node) as string init $ctx.hook;
        return $f($n);
    }
    def pt as RwPlain init rwPlain($n);
    match ($n.kind) {
        when "emphasis", "strong" {
            if (not $pt.ok or not rwContentOk($pt.text) or rwTextProblem($pt.text) != "") {
                rwLose(
                    $ctx,
                    $at,
                    "rst writes " + rwArticle($n.kind) + " of plain text without spaces " +
                        "at its ends");
                return "";
            }
            def d as string init "*";
            if ($n.kind == "strong") {
                $d = "**";
            }
            return rwWrapped($d + rwEscape($pt.text) + $d, rwFirst($pt.text), $prev, $next);
        }
        when "cite", "subscript", "superscript" {
            if (not $pt.ok or not rwContentOk($pt.text)) {
                rwLose(
                    $ctx,
                    $at,
                    "rst writes " + rwArticle($n.kind) + " of plain text without spaces " +
                        "at its ends");
                return "";
            }
            if ($n.kind == "cite") {
                return rwWrapped("`" + rwEscape($pt.text) + "`", rwFirst($pt.text), $prev, $next);
            }
            return rwRole(
                strings.replace(strings.replace($n.kind, "script", ""), "super", "sup"),
                $pt.text,
                $prev,
                $next);
        }
        when "abbr" {
            if (not $pt.ok or not rwContentOk($pt.text) or
                ($n.title == "" and regex.matches('\(.+\)$', $pt.text))) {
                rwLose($ctx, $at, "rst writes an abbreviation of plain text");
                return "";
            }
            if ($n.title == "") {
                return rwRole("abbr", $pt.text, $prev, $next);
            }
            return rwRole("abbr", $pt.text + " (" + $n.title + ")", $prev, $next);
        }
        when "codespan" {
            if (not rwContentOk($n.text)) {
                rwLose($ctx, $at, "rst writes a literal without spaces at its ends");
                return "";
            }
            if (strings.contains($n.text, "``") or strings.endsWith($n.text, "`")) {
                return rwRole("literal", $n.text, $prev, $next);
            }
            return rwWrapped("``" + $n.text + "``", rwFirst($n.text), $prev, $next);
        }
        when "math_inline" {
            if (not rwContentOk($n.text) or regex.matches('(^|[^\\])`', $n.text) or
                strings.endsWith($n.text, "\\")) {
                rwLose($ctx, $at, "rst's math role cannot hold this TeX");
                return "";
            }
            return rwWrapped(":math:`" + $n.text + "`", ":", $prev, $next);
        }
        when "link" {
            if (not $pt.ok or not rwContentOk($pt.text) or regex.matches('[\s<>]', $n.url) or
                $n.url == "" or $n.title != "" or len($n.attrs) > 0) {
                rwLose($ctx, $at, "rst writes a link of plain text to a URL without spaces");
                return "";
            }
            def url as string init strings.replace($n.url, "\\", "\\\\");
            if (strings.endsWith($url, "_")) {
                $url = $url[..len($url) - 1] + "\\_";
            }
            return rwWrapped(
                "`" + rwEscape($pt.text) + " <" + $url + ">`__",
                rwFirst($pt.text),
                $prev,
                $next);
        }
        when "footnote_ref", "citation_ref" {
            if (not regex.matches('^(?:[0-9]+|#|\*|#?[\pL\pN]+(?:[-._+:][\pL\pN]+)*)$', $n.text)) {
                rwLose($ctx, $at, "a note label cannot be this text");
                return "";
            }
            return rwWrapped("[" + $n.text + "]_", $n.text, $prev, $next);
        }
    }
    rwLose($ctx, $at, "rst has no " + $n.kind + " here");
    return "";
}

# rwWrap wraps a paragraph's text at its wrap markers (0: no wrapping).
func rwWrap(s as string, width as int) as string {
    if ($width <= 0 or not strings.contains($s, RW_BREAK)) {
        return strings.replace($s, RW_BREAK, " ");
    }
    def words as list of string init strings.split($s, RW_BREAK);
    def lines as list of string init [];
    def cur as string init $words[0];
    for (def w in $words[1..]) {
        if (len($cur) + 1 + len($w) > $width) {
            $lines[] = $cur;
            $cur = $w;
        } else {
            $cur = $cur + " " + $w;
        }
    }
    $lines[] = $cur;
    return strings.join($lines, "\n");
}

# rwLineStart makes the first line of a paragraph read as text: a punctuation
# character or an enumerator that would open another block is escaped.
func rwLineStart(s as string) as string {
    if ($s == "") {
        return $s;
    }
    def c as string init $s[..1];
    if ($c == "\\" or $c == " ") {
        return $s;
    }
    if (not regex.matches('^[\pL\pN]$', $c) or regex.matches(ENUM_RE, $s) or
        regex.matches(ENUM_PARENS_RE, $s)) {
        return "\\" + $s;
    }
    return $s;
}

# rwRun writes a run of inline content as a paragraph's lines.
func rwRun(ns as list of doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    def raw as string init rwInlines($ns, $ctx, $at, false);
    if ($raw == "") {
        return "";
    }
    if (rwIsSpace(rwFirst($raw)) or rwIsSpace(rwLast($raw))) {
        rwLose($ctx, $at, "a reST paragraph cannot start or end with a space");
        return "";
    }
    if (strings.endsWith($raw, "::")) {
        $raw = $raw[..len($raw) - 1] + "\\:";
    }
    def out as string init rwWrap($raw, $width);
    if ($ns[0].kind == "text") {
        $out = rwLineStart($out);
    }
    # A lone line shorter than 4 characters is no transition or overline.
    def first as string init strings.split($out, "\n")[0];
    if (adornChar($first) != "" and ($first != $out or len($out) >= 4)) {
        rwLose($ctx, $at, "rst reads a line of one repeated punctuation character as an adornment");
        return "";
    }
    return $out;
}

# rwIndent indents every line that is not empty.
# rwInner is the width left for content indented `used` columns (0: none).
func rwInner(width as int, used as int) as int {
    if ($width <= 0) {
        return 0;
    }
    if ($width - $used < 20) {
        return 20;
    }
    return $width - $used;
}

func rwIndent(s as string, pad as string) as string {
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if ($line == "") {
            $out[] = "";
        } else {
            $out[] = $pad + $line;
        }
    }
    return strings.join($out, "\n");
}

# rwHang puts `first` before the first line and indents the rest under it.
func rwHang(s as string, first as string) as string {
    def pad as string init strings.replicate(" ", len($first));
    def body as string init rwIndent($s, $pad);
    if (strings.startsWith($body, $pad)) {
        return $first + $body[len($pad)..];
    }
    return strings.trimRight($first) + "\n" + $body;
}

func rwIsInline(n as doctree.Node) as bool {
    return lists.contains(
        [
            "text",
            "codespan",
            "strong",
            "emphasis",
            "subscript",
            "superscript",
            "link",
            "footnote_ref",
            "citation_ref",
            "span",
            "cite",
            "abbr",
            "math_inline",
            "image",
            "line_break",
            "html_inline",
            "strikethrough",
            "highlight",
            "underline",
            "ref"
        ],
        $n.kind);
}

# rwAbsorbs reports whether a block absorbs an indented block written after
# it (a quote would become part of it): anything but a paragraph, a section
# title or a transition.
func rwAbsorbs(kind as string) as bool {
    return $kind != "" and $kind != "paragraph" and $kind != "heading" and
        $kind != "thematic_break";
}

func rwBlocks(
    ns as list of doctree.Node,
    ctx as RwCtx,
    at as string,
    width as int,
    top as bool) as string {
    def parts as list of string init [];
    def prev as string init "";
    def run as list of doctree.Node init [];
    def runAt as string init "";
    def k as int init 0;
    for (def b in $ns) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if (rwIsInline($b)) {
            if (len($run) == 0) {
                $runAt = $here;
            }
            $run[] = $b;
            continue;
        }
        if (len($run) > 0) {
            $parts[] = rwRun($run, $ctx, $runAt, $width);
            $run = [];
            $prev = "paragraph";
        }
        def s as string init rwBlock($b, $ctx, $here, $width, $top);
        if ($s == "") {
            continue;
        }
        if ($b.kind == "quote" and (rwAbsorbs($prev) or $prev == "quote") and
            not maps.has($b.attrs, "class")) {
            # An empty comment ends the block before, which would take the
            # quote in.
            $parts[] = "..";
        } elseif ($b.kind == $prev and ($prev == "list" or $prev == "definition_list")) {
            # Two lists in a row would read back as one.
            $parts[] = "..";
        }
        $parts[] = $s;
        $prev = $b.kind;
    }
    if (len($run) > 0) {
        $parts[] = rwRun($run, $ctx, $runAt, $width);
    }
    return strings.join($parts, "\n\n");
}

# rwDirective writes a directive: `.. name:: arg`, its options, and its
# content indented three columns.
func rwDirective(
    name as string,
    arg as string,
    options as list of string,
    body as string) as string {
    def head as string init ".. " + $name + "::";
    if ($arg != "") {
        $head = $head + " " + $arg;
    }
    def lines as list of string init [$head];
    for (def o in $options) {
        $lines[] = "   " + $o;
    }
    if ($body != "") {
        $lines[] = "";
        $lines[] = rwIndent($body, "   ");
    }
    return strings.join($lines, "\n");
}

# rwArgOk reports whether text is a directive argument that reads back as it is.
func rwArgOk(s as string) as bool {
    return $s != "" and strings.trim($s) == $s and not regex.matches('[\n\r\t]', $s);
}

func rwClassOk(cls as string) as bool {
    return $cls != "" and classNames($cls) == $cls;
}

# rwLiteral reports whether text survives as an indented literal: no tab or
# form feed, no white space ending a line, no blank line at either end, a
# line that is not indented.
func rwLiteral(text as string) as bool {
    if ($text == "" or regex.matches('[\t\x0b\f\r]', $text) or
        regex.matches('[ \pZ](\n|$)', $text)) {
        return false;
    }
    def lines as list of string init strings.split($text, "\n");
    if ($lines[0] == "" or $lines[len($lines) - 1] == "") {
        return false;
    }
    # The reader dedents the block by its least indent: one line must have none.
    for (def l in $lines) {
        if ($l != "" and not regex.matches('^[ \pZ]', $l)) {
            return true;
        }
    }
    return false;
}

# rwDoctest writes a doctest block (a `pycon` code block of class
# `doctest-block`, text that rwLiteral accepted) as its lines: the reader takes
# a body element starting `>>> ` up to the next blank line as one.
func rwDoctest(n as doctree.Node, ctx as RwCtx, at as string) as string {
    if ($n.lang != "pycon" or len($n.attrs) != 1) {
        rwLose($ctx, $at, "rst writes a doctest block as pycon code with no other attribute");
        return "";
    }
    if (not regex.matches(DOCTEST_RE, strings.split($n.text, "\n")[0])) {
        rwLose($ctx, $at + "/text", "a doctest block's text starts with \">>> \"");
        return "";
    }
    if (strings.contains($n.text, "\n\n")) {
        rwLose($ctx, $at + "/text", "a doctest block cannot hold a blank line");
        return "";
    }
    return $n.text;
}

func rwBlock(n as doctree.Node, ctx as RwCtx, at as string, width as int, top as bool) as string {
    if (doctree.extensionName($n) != "" and $ctx.hook != null) {
        def f as func(doctree.Node) as string init $ctx.hook;
        return $f($n);
    }
    match ($n.kind) {
        when "paragraph" {
            if ($top and $ctx.subtitle and doctree.attr($n, "class") == "subtitle") {
                return rwSection($n, $ctx, $at, $ctx.chars[1..2]);
            }
            return rwParagraph($n, $ctx, $at, $width);
        }
        when "heading" {
            if (not $top) {
                rwLose($ctx, $at, "rst has section titles at the top level only");
                return "";
            }
            return rwSection(
                $n,
                $ctx,
                $at,
                rwStyle($ctx, $n.level, doctree.attr($n, "class") == "title"));
        }
        when "code" {
            if (not rwLiteral($n.text)) {
                rwLose($ctx, $at + "/text", "rst cannot keep this code block's text as written");
                return "";
            }
            if (doctree.attr($n, "class") == "literal-block" and $n.lang == "") {
                return "::\n\n" + rwIndent($n.text, "   ");
            }
            if (doctree.attr($n, "class") == "doctest-block") {
                return rwDoctest($n, $ctx, $at);
            }
            if (maps.has($n.attrs, "class") or regex.matches('[\sA-Z]', $n.lang)) {
                rwLose($ctx, $at, "rst writes a code block's language in lowercase and no class");
                return "";
            }
            return rwDirective("code", $n.lang, [], $n.text);
        }
        when "math" {
            if (not rwLiteral($n.text) or regex.matches('\n\s*\n', $n.text)) {
                rwLose($ctx, $at + "/text", "rst's math directive cannot hold this TeX");
                return "";
            }
            def mopts as list of string init [];
            if (maps.has($n.attrs, "class")) {
                if (not rwClassOk($n.attrs["class"])) {
                    rwLose($ctx, $at + "/attrs/class", "a directive's class reads back changed");
                    return "";
                }
                $mopts[] = ":class: " + $n.attrs["class"];
            }
            return rwDirective("math", "", $mopts, $n.text);
        }
        when "html_block" {
            if (not rwLiteral($n.text)) {
                rwLose($ctx, $at + "/text", "rst's raw directive cannot keep this HTML as written");
                return "";
            }
            return rwDirective("raw", "html", [], $n.text);
        }
        when "thematic_break" {
            if (not $top) {
                rwLose($ctx, $at, "rst has transitions at the top level only");
                return "";
            }
            return "----------";
        }
        when "list" { return rwList($n, $ctx, $at, $width); }
        when "definition_list" { return rwDefList($n, $ctx, $at, $width); }
        when "quote" { return rwQuote($n, $ctx, $at, $width); }
        when "line_block" { return rwLineBlock($n, $ctx, $at); }
        when "table" { return rwTable($n, $ctx, $at); }
        when "footnote", "citation" {
            def label as string init doctree.attr($n, "label");
            if (not regex.matches('^(?:[0-9]+|#?[\pL\pN]+(?:[-._+:][\pL\pN]+)*)$', $label)) {
                rwLose($ctx, $at + "/attrs/label", "a note label cannot be this text");
                return "";
            }
            def body as string init rwBlocks($n.children, $ctx, $at, 0, false);
            return rwHang($body, ".. [" + $label + "] ");
        }
        when "admonition", "topic", "rubric", "container", "figure", "toc" {
            return rwDirectiveNode($n, $ctx, $at, $width);
        }
    }
    rwLose($ctx, $at, "rst has no " + $n.kind);
    return "";
}

func rwParagraph(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    if (len($n.children) == 1 and $n.children[0].kind == "image" and len($n.attrs) == 0) {
        return rwImage($n.children[0], $ctx, $at + "/children/0");
    }
    if (len($n.attrs) > 0) {
        rwLose($ctx, $at + "/attrs", "rst writes no attribute of this paragraph");
        return "";
    }
    return rwRun($n.children, $ctx, $at, $width);
}

# rwImageOptions are an image's options: its alt text (when it is not the
# URL) and size.
func rwImageOptions(img as doctree.Node, ctx as RwCtx, at as string) as list of string {
    def out as list of string init [];
    if (regex.matches('\s', $img.url) or $img.url == "" or $img.title != "") {
        rwLose($ctx, $at, "rst writes an image of a URL without spaces and no title");
        return ["?"];
    }
    if ($img.text != $img.url) {
        if (not rwArgOk($img.text)) {
            rwLose($ctx, $at + "/text", "an image's alt text is one trimmed line");
            return ["?"];
        }
        $out[] = ":alt: " + $img.text;
    }
    for (def k in lists.sort(maps.keys($img.attrs))) {
        def ok as bool init ($k == "width" or $k == "height") and rwArgOk($img.attrs[$k]);
        if ($k == "class") {
            $ok = rwClassOk($img.attrs[$k]);
        }
        if (not $ok) {
            rwLose(
                $ctx,
                $at + "/attrs/" + $k,
                "rst writes an image's width, height and class only");
            return ["?"];
        }
        $out[] = ":" + $k + ": " + $img.attrs[$k];
    }
    return $out;
}

func rwImage(img as doctree.Node, ctx as RwCtx, at as string) as string {
    def opts as list of string init rwImageOptions($img, $ctx, $at);
    if (len($opts) == 1 and $opts[0] == "?") {
        return "";
    }
    return rwDirective("image", $img.url, $opts, "");
}

func rwItem(item as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    return rwBody($item.children, $ctx, $at, $width);
}

# rwBody writes a list item's or a definition's body. The reader leaves a lone
# image there bare, as it does a lone paragraph's text.
func rwBody(ns as list of doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    if (len($ns) == 1 and $ns[0].kind == "image") {
        return rwImage($ns[0], $ctx, $at + "/children/0");
    }
    return rwBlocks($ns, $ctx, $at, $width, false);
}

func rwList(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    def seq as string init "arabic";
    match (doctree.attr($n, "enumtype")) {
        when "a" { $seq = "loweralpha"; }
        when "A" { $seq = "upperalpha"; }
        when "i" { $seq = "lowerroman"; }
        when "I" { $seq = "upperroman"; }
    }
    def ord as int init 1;
    if (maps.has($n.attrs, "start")) {
        $ord = convert.toInt($n.attrs["start"]);
    }
    def bullet as string init $ctx.bullet;
    if ($bullet == "") {
        $bullet = "-";
    }
    def items as list of string init [];
    def k as int init 0;
    for (def item in $n.children) {
        def marker as string init $bullet;
        if ($n.ordered) {
            $marker = enumText($ord + $k, $seq, "period");
            if ($marker == "." or $marker == "") {
                rwLose($ctx, $at + "/children/{$k}", "this enumerator has no reST form");
                return "";
            }
        }
        def body as string init rwItem(
            $item,
            $ctx,
            $at + "/children/{$k}",
            rwInner($width, len($marker) + 1));
        $items[] = rwHang($body, $marker + " ");
        $k = $k + 1;
    }
    return strings.join($items, "\n\n");
}

func rwDefList(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    def cls as string init doctree.attr($n, "class");
    def field as bool init $cls == "field-list" or $cls == "docinfo";
    if (len($n.attrs) > 0 and not $field) {
        rwLose(
            $ctx,
            $at + "/attrs",
            "rst writes a definition list of class field-list or docinfo only");
        return "";
    }
    def parts as list of string init [];
    def k as int init 0;
    def term as string init "";
    for (def c in $n.children) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if ($c.kind == "def_term") {
            $term = rwTerm($c, $ctx, $here, $field);
            if ($term == "") {
                return "";
            }
            continue;
        }
        def body as string init rwBody($c.children, $ctx, $here, 0);
        if ($field) {
            $parts[] = rwHang($body, ":" + $term + ": ");
        } else {
            $parts[] = $term + "\n" + rwIndent($body, "   ");
        }
        $term = "";
    }
    return strings.join($parts, "\n\n");
}

# rwTerm writes a definition's term (with its classifiers) or a field's name,
# one line.
func rwTerm(t as doctree.Node, ctx as RwCtx, at as string, field as bool) as string {
    def parts as list of string init [];
    def plain as list of doctree.Node init [];
    def k as int init 0;
    while ($k < len($t.children)) {
        def c as doctree.Node init $t.children[$k];
        if ($c.kind == "span" and doctree.attr($c, "class") == "classifier-delimiter" and
            not $field and
            $k + 2 < len($t.children) and $t.children[$k + 1].kind == "text" and
            $t.children[$k + 1].text == " " and doctree.attr($t.children[$k + 2], "class") ==
            "classifier") {
            $parts[] = rwInlines($plain, $ctx, $at, true);
            $plain = $t.children[$k + 2].children;
            $k = $k + 3;
            continue;
        }
        $plain[] = $c;
        $k = $k + 1;
    }
    $parts[] = rwInlines($plain, $ctx, $at, true);
    def line as string init strings.replace(strings.join($parts, " : "), RW_BREAK, " ");
    if ($line == "" or rwIsSpace(rwFirst($line)) or rwIsSpace(rwLast($line))) {
        rwLose($ctx, $at, "a term is one line of text");
        return "";
    }
    if ($field or $t.children[0].kind != "text") {
        return $line;
    }
    return rwLineStart($line);
}

func rwQuote(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    def kids as list of doctree.Node init $n.children;
    def attribution as string init "";
    def last as int init len($kids) - 1;
    if ($last >= 0 and doctree.attr($kids[$last], "class") == "attribution" and
        len($kids[$last].children) > 0 and $kids[$last].children[0].kind == "text" and
        strings.startsWith($kids[$last].children[0].text, "\u2014")) {
        def a as doctree.Node init $kids[$last];
        $a.attrs = {};
        $a.children[0].text = $a.children[0].text[1..];
        if ($a.children[0].text == "") {
            $a.children = $a.children[1..];
        }
        def text as string init rwRun($a.children, $ctx, $at + "/children/{$last}", 0);
        $attribution = "-- " + $text;
        $kids = $kids[..$last];
    }
    def body as string init rwBlocks($kids, $ctx, $at, $width, false);
    if ($attribution != "") {
        $body = $body + "\n\n" + $attribution;
    }
    def cls as string init doctree.attr($n, "class");
    if ($cls != "") {
        if (not lists.contains(["epigraph", "highlights", "pull-quote"], $cls)) {
            rwLose(
                $ctx,
                $at + "/attrs/class",
                "rst writes a quote of class epigraph, highlights or pull-quote only");
            return "";
        }
        return rwDirective($cls, "", [], $body);
    }
    return rwIndent($body, "    ");
}

func rwLineBlock(n as doctree.Node, ctx as RwCtx, at as string) as string {
    def lines as list of string init [];
    def k as int init 0;
    for (def c in $n.children) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if ($c.kind == "line_block") {
            for (def l in strings.split(rwLineBlock($c, $ctx, $here), "\n")) {
                $lines[] = "|    " + $l[2..];
            }
            continue;
        }
        def text as string init strings.replace(
            rwInlines($c.children, $ctx, $here, false),
            RW_BREAK,
            " ");
        if (rwIsSpace(rwFirst($text)) or rwIsSpace(rwLast($text))) {
            rwLose($ctx, $here, "a line of a line block cannot start or end with a space");
            return "";
        }
        if ($text == "") {
            $lines[] = "|";
        } else {
            $lines[] = "| " + $text;
        }
    }
    return strings.join($lines, "\n");
}

# rwCell writes a table cell's content as lines.
func rwCell(cell as doctree.Node, ctx as RwCtx, at as string) as list of string {
    def body as string init rwBlocks($cell.children, $ctx, $at, 0, false);
    if ($body == "") {
        return [];
    }
    return strings.split($body, "\n");
}

func rwTable(n as doctree.Node, ctx as RwCtx, at as string) as string {
    if (len($n.children) == 0 or len($n.children[0].children) == 0) {
        rwLose($ctx, $at, "a reST table needs a row with cells");
        return "";
    }
    def cols as int init len($n.children[0].children);
    def heads as int init 1;
    if (maps.has($n.attrs, "headerRows")) {
        $heads = convert.toInt($n.attrs["headerRows"]);
    }
    if ($heads >= len($n.children) and $heads > 0) {
        rwLose($ctx, $at + "/attrs/headerRows", "a grid table's header rows leave no body row");
        return "";
    }
    def grid as list of list of list of string init [];
    def widths as list of int init [];
    for (def c in 0..$cols) {
        $widths[] = 1;
    }
    def r as int init 0;
    for (def row in $n.children) {
        def rowAt as string init $at + "/children/{$r}";
        if (len($row.children) != $cols) {
            rwLose($ctx, $rowAt, "every row of a grid table has the first row's cells");
            return "";
        }
        def cells as list of list of string init [];
        def c as int init 0;
        for (def cell in $row.children) {
            def lines as list of string init rwCell($cell, $ctx, $rowAt + "/children/{$c}");
            for (def l in $lines) {
                if (len($l) > $widths[$c]) {
                    $widths[$c] = len($l);
                }
            }
            $cells[] = $lines;
            $c = $c + 1;
        }
        $grid[] = $cells;
        $r = $r + 1;
    }
    def rule as list of string init [];
    def headRule as list of string init [];
    for (def w in $widths) {
        $rule[] = strings.replicate("-", $w + 2);
        $headRule[] = strings.replicate("=", $w + 2);
    }
    def out as list of string init ["+" + strings.join($rule, "+") + "+"];
    $r = 0;
    for (def cells in $grid) {
        def height as int init 1;
        for (def lines in $cells) {
            if (len($lines) > $height) {
                $height = len($lines);
            }
        }
        for (def h in 0..$height) {
            def parts as list of string init [];
            for (def c in 0..$cols) {
                def l as string init "";
                if ($h < len($cells[$c])) {
                    $l = $cells[$c][$h];
                }
                $parts[] = " " + $l + strings.replicate(" ", $widths[$c] - len($l)) + " ";
            }
            $out[] = "|" + strings.join($parts, "|") + "|";
        }
        if ($r == $heads - 1) {
            $out[] = "+" + strings.join($headRule, "+") + "+";
        } else {
            $out[] = "+" + strings.join($rule, "+") + "+";
        }
        $r = $r + 1;
    }
    return strings.join($out, "\n");
}

# rwStyle is the adornment character of a section title of `level`; a
# subtitle takes the second and pushes every level from 2 one down.
func rwStyle(ctx as RwCtx, level as int, title as bool) as string {
    def k as int init $level - 1;
    if ($ctx.subtitle and $level >= 2) {
        $k = $level;
    }
    if ($title) {
        $k = 0;
    }
    return $ctx.chars[$k..$k + 1];
}

# rwSection writes a section title: its text over an underline as long.
func rwSection(n as doctree.Node, ctx as RwCtx, at as string, style as string) as string {
    def raw as string init strings.replace(rwInlines($n.children, $ctx, $at, false), RW_BREAK, " ");
    if ($raw == "" or rwIsSpace(rwFirst($raw)) or rwIsSpace(rwLast($raw))) {
        rwLose($ctx, $at, "a section title is one line of text without spaces at its ends");
        return "";
    }
    if ($n.children[0].kind == "text") {
        $raw = rwLineStart($raw);
    }
    if (adornChar($raw) != "") {
        rwLose($ctx, $at, "rst reads a line of one repeated punctuation character as an adornment");
        return "";
    }
    def width as int init len($raw);
    if ($width < 4) {
        $width = 4;
    }
    return $raw + "\n" + strings.replicate($style, $width);
}

func rwDirectiveNode(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    def options as list of string init [];
    def attrs as map of string to string init $n.attrs;
    if (maps.has($attrs, "class") and $n.kind != "container" and $n.kind != "figure" and
        not ($n.kind == "topic" and $attrs["class"] == "sidebar")) {
        if (not rwClassOk($attrs["class"])) {
            rwLose($ctx, $at + "/attrs/class", "a directive's class reads back changed");
            return "";
        }
        $options[] = ":class: " + $attrs["class"];
        $attrs = maps.without($attrs, ["class"]);
    }
    match ($n.kind) {
        when "admonition" {
            if (len($attrs) > 0 or len($n.children) == 0) {
                rwLose(
                    $ctx,
                    $at,
                    "rst writes an admonition with content and no attribute but its class");
                return "";
            }
            def body as string init rwBlocks($n.children, $ctx, $at, $width, false);
            if ($n.title == "" and lists.contains(ADMONITIONS, $n.lang)) {
                return rwDirective($n.lang, "", $options, $body);
            }
            if ($n.title != "" and rwArgOk($n.title) and slugOf($n.title) == $n.lang) {
                return rwDirective("admonition", $n.title, $options, $body);
            }
            rwLose($ctx, $at, "rst cannot write this admonition's kind and title");
            return "";
        }
        when "topic" {
            def name as string init "topic";
            if (doctree.attr($n, "class") == "sidebar") {
                $name = "sidebar";
                $attrs = maps.without($attrs, ["class"]);
            }
            if (len($attrs) > 0 or not rwArgOk($n.title) or len($n.children) == 0) {
                rwLose($ctx, $at, "rst writes a topic with a one-line title and content");
                return "";
            }
            return rwDirective(
                $name,
                $n.title,
                $options,
                rwBlocks($n.children, $ctx, $at, $width, false));
        }
        when "rubric" {
            def arg as string init strings.replace(
                rwInlines($n.children, $ctx, $at, false),
                RW_BREAK,
                " ");
            if (len($attrs) > 0 or not rwArgOk($arg)) {
                rwLose($ctx, $at, "rst writes a rubric of one line of text");
                return "";
            }
            return rwDirective("rubric", $arg, $options, "");
        }
        when "container" {
            def name as string init "container";
            def arg as string init "";
            if (maps.has($attrs, "class")) {
                $arg = $attrs["class"];
                if ($arg == "compound") {
                    $name = "compound";
                    $arg = "";
                } elseif (not rwClassOk($arg)) {
                    rwLose($ctx, $at + "/attrs/class", "a container's class reads back changed");
                    return "";
                }
                $attrs = maps.without($attrs, ["class"]);
            }
            if (len($attrs) > 0 or len($n.children) == 0) {
                rwLose(
                    $ctx,
                    $at,
                    "rst writes a container with content and no attribute but its class");
                return "";
            }
            return rwDirective(
                $name,
                $arg,
                $options,
                rwBlocks($n.children, $ctx, $at, $width, false));
        }
        when "toc" {
            if (len($attrs) > len(maps.intersect($attrs, {"depth": ""})) or
                ($n.title != "" and not rwArgOk($n.title))) {
                rwLose($ctx, $at, "rst writes a contents list with a one-line title and a depth");
                return "";
            }
            if (maps.has($attrs, "depth")) {
                $options[] = ":depth: " + $attrs["depth"];
            }
            return rwDirective("contents", $n.title, $options, "");
        }
    }
    return rwFigure($n, $ctx, $at, $width);
}

func rwFigure(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    if (len($n.children) == 0 or $n.children[0].kind != "image") {
        rwLose($ctx, $at, "a figure directive opens with its image");
        return "";
    }
    def img as doctree.Node init $n.children[0];
    def options as list of string init rwImageOptions($img, $ctx, $at + "/children/0");
    if (len($options) == 1 and $options[0] == "?") {
        return "";
    }
    for (def k in lists.sort(maps.keys($n.attrs))) {
        if ($k == "class" and rwClassOk($n.attrs[$k])) {
            $options[] = ":figclass: " + $n.attrs[$k];
        } elseif ($k == "width" and rwArgOk($n.attrs[$k])) {
            $options[] = ":figwidth: " + $n.attrs[$k];
        } else {
            rwLose($ctx, $at + "/attrs/" + $k, "a figure directive cannot carry the attribute");
            return "";
        }
    }
    def parts as list of string init [];
    def k as int init 1;
    for (def c in $n.children[1..]) {
        def here as string init $at + "/children/{$k}";
        if ($c.kind == "caption" and $k == 1) {
            $parts[] = rwRun($c.children, $ctx, $here, $width);
        } elseif ($c.kind == "legend" and $k == len($n.children) - 1) {
            if ($k == 1) {
                $parts[] = "..";
            }
            $parts[] = rwBlocks($c.children, $ctx, $here, $width, false);
        } else {
            rwLose($ctx, $here, "a figure directive holds an image, a caption and a legend");
            return "";
        }
        $k = $k + 1;
    }
    return rwDirective("figure", $img.url, $options, strings.join($parts, "\n\n"));
}

