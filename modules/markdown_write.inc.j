# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# markdown_write.inc.j - the Markdown and MyST writer (M31.5). Included
# (textual splice) into markdown.j and into myst.j, which share it: MyST is
# CommonMark plus directives and roles, and `MwCtx.myst` switches the second
# half on. It declares no `use` of its own and relies on the includer's
# imports (`strings`, `regex`, `convert`, `lists`, `maps`, `channel`, the
# `doctree` alias), on doc_write_shared.inc.j, which the includer splices in
# too, and on one function of the includer, `mwReread(src, math, meta)`,
# which reads the written text back for the check that ends every write.
# Private to its includer; every name here starts with `mw` so the two
# includers' own names never clash with it.
#
# The writer is strict. A construct the target cannot express is refused
# (kind "doctree", naming the node's JSON Pointer in the tree's normal form)
# unless onLoss is "drop", in which case it is left out. What the capability
# table cannot say (an emphasis CommonMark's flanking rules cannot delimit, a
# loose list item holding bare inline content, ...) is checked here, and the
# output is read back and compared with the tree (`doctree.difference`), so
# no write returns text that reads back as something else.
# lint-disable-file: L201

# The options of a write, whichever module's options struct they came from.
def struct MwOpts {
    width as int,
    bullet as string,
    emphasis as string,
    strong as string,
    headingStyle as string,
    onLoss as string,
    hook as func(doctree.Node) as string
};

# The state of a write: read-only, passed down by value. `heading`, `cell`
# and `link` say where inline content is written; `open` lists the
# delimiters of the styled runs around it, whose openers are still unmatched
# where it stands; `alt` counts the styled runs around it written with a
# delimiter other than the first tried. `lost` collects the losses under onLoss
# "drop" (a channel, as its copies share what is sent); with `probe`, set while
# a delimiter is tried, a loss is thrown instead.
def struct MwCtx {
    myst as bool,
    math as bool,
    refuse as bool,
    where as string,
    o as MwOpts,
    heading as bool,
    cell as bool,
    link as bool,
    open as list of string,
    alt as int,
    lost as channel of MwLoss,
    probe as bool
};

# A loss under onLoss "drop": `at` is the pointer of what is left out. mwWrite
# takes the losses of a pass out of the tree and writes again, so what is
# written is always read back.
def struct MwLoss {
    kind as string,
    message as string,
    at as string
};

def const MW_LOSS as string init "markdown-write-loss";

# The marker of a place where a paragraph may wrap: a single space between two
# words of a text node. A real U+E000 in text is written as an entity, so the
# marker never stands for itself.
def const MW_BREAK as string init "\uE000";
# A stand-in for a neighbouring character not yet known: punctuation, so the
# flanking rules see a delimiter there, and none of the delimiter characters.
def const MW_PUNCT as string init "§";
# The admonition kinds GitHub's alert syntax writes.
def const MW_ALERTS as list of string init ["note", "tip", "important", "warning", "caution"];
# The attribute names an attribute list (`{key="value"}`) can carry.
def const MW_ATTR_NAME as string init '^[^\s"={}#.][^\s"={}]*$';
# The characters a paragraph line may not start with: each would open a block
# (or, with `%`, a MyST comment) there, so it is written as an entity.
# A line of `=` alone would underline the line before it as a heading.
def const MW_LINE_START as string init '^(?:[#>+\-:|0-9%]|=+$)';
# The white space a paragraph line, a heading or a cell is trimmed of.
def const MW_SPACE as string init '^[\t\n\x0b\f\r\x{85}\pZ]$';
# The front-matter keys `frontMatterMeta` gives a meaning of its own.
def const MW_META_KEYS as list of string init [
    "title",
    "subtitle",
    "date",
    "lang",
    "language",
    "author",
    "authors",
    "keywords"
];

# --- failing -------------------------------------------------------------

# mwLose refuses a construct: kind "doctree" under onLoss "refuse"; under "drop"
# it records the loss and returns, and the output is not used.
func mwLose(ctx as MwCtx, at as string, msg as string) {
    def m as string init $ctx.where + ": " + $at + ": " + $msg;
    if ($ctx.refuse) {
        throw Error{kind: "doctree", message: $m + " (onLoss \"refuse\")"};
    }
    def l as MwLoss init MwLoss{kind: MW_LOSS, message: $m + " (onLoss \"drop\")", at: $at};
    if ($ctx.probe or channel.size($ctx.lost) >= WD_LOSS_BATCH) {
        # The delimiter tried does not do, or this is enough for one pass.
        throw $l;
    }
    channel.send($ctx.lost, $l);
}

func mwFail(where as string, msg as string) {
    throw Error{kind: "doctree", message: $where + ": " + $msg};
}

# --- characters ------------------------------------------------------------

func mwIsSpace(c as string) as bool {
    return $c == "" or regex.matches(MW_SPACE, $c);
}

func mwIsPunct(c as string) as bool {
    return regex.matches('^[\pP\pS]$', $c);
}

func mwIsAlnum(c as string) as bool {
    return regex.matches('^[\pL\pN]$', $c);
}

func mwEntity(c as string) as string {
    return "&#" + convert.toString(convert.toCodepoint($c)) + ";";
}

func mwFirst(s as string) as string {
    if ($s == "") {
        return "";
    }
    return $s[..1];
}

func mwLast(s as string) as string {
    if ($s == "") {
        return "";
    }
    return $s[len($s) - 1..];
}

# mwTail is the last character of written text as a delimiter after it sees
# it: MW_PUNCT for an escaped one, which is punctuation and joins no run.
func mwTail(s as string) as string {
    def c as string init mwLast($s);
    if (not regex.matches('^[!-/:-@\[-`{-~]$', $c)) {
        return $c;
    }
    def k as int init len($s) - 2;
    def odd as bool init false;
    while ($k >= 0 and $s[$k..$k + 1] == "\\") {
        $odd = not $odd;
        $k = $k - 1;
    }
    if ($odd) {
        return MW_PUNCT;
    }
    return $c;
}

# mwEdges writes the white space at either end of `s` as entities: a
# paragraph line, a heading, a cell and an emphasis lose it otherwise.
func mwEdges(s as string) as string {
    if ($s == "" or not (mwIsSpace(mwFirst($s)) or mwIsSpace(mwLast($s)))) {
        return $s;
    }
    def cs as list of string init strings.chars($s);
    def a as int init 0;
    while ($a < len($cs) and mwIsSpace($cs[$a])) {
        $cs[$a] = mwEntity($cs[$a]);
        $a = $a + 1;
    }
    def b as int init len($cs) - 1;
    while ($b >= $a and mwIsSpace($cs[$b])) {
        $cs[$b] = mwEntity($cs[$b]);
        $b = $b - 1;
    }
    return strings.join($cs, "");
}

# mwFixLine makes one written line read as text where it stands: white space
# at its ends and a first character that would open a block become entities.
func mwFixLine(line as string, myst as bool) as string {
    def s as string init mwEdges($line);
    if ($s == "" or not regex.matches(MW_LINE_START, $s)) {
        return $s;
    }
    if ($s[..1] == "%" and not $myst) {
        return $s;
    }
    return mwEntity($s[..1]) + $s[1..];
}

# mwFixLines is mwFixLine for every line of `s`.
func mwFixLines(s as string, myst as bool) as string {
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        $out[] = mwFixLine($line, $myst);
    }
    return strings.join($out, "\n");
}

# mwUnbreak turns every wrap marker back into a space.
func mwUnbreak(s as string) as string {
    if (not strings.contains($s, MW_BREAK)) {
        return $s;
    }
    return strings.replace($s, MW_BREAK, " ");
}

# mwWrap wraps the lines of a paragraph at its wrap markers to `width`
# columns (0: no wrapping); the markers left become spaces.
func mwWrap(s as string, width as int) as string {
    if ($width <= 0 or not strings.contains($s, MW_BREAK)) {
        return mwUnbreak($s);
    }
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        def words as list of string init strings.split($line, MW_BREAK);
        def cur as string init $words[0];
        for (def w in $words[1..]) {
            if (len($cur) + 1 + len($w) > $width) {
                $out[] = $cur;
                $cur = $w;
            } else {
                $cur = $cur + " " + $w;
            }
        }
        $out[] = $cur;
    }
    return strings.join($out, "\n");
}

# mwIndent puts `first` before the first line of `s` and `rest` before every
# other line that is not empty (an empty line stays empty).
func mwIndent(s as string, first as string, rest as string) as string {
    def lines as list of string init strings.split($s, "\n");
    def out as list of string init [];
    for (def k in 0..len($lines)) {
        if ($k == 0) {
            if ($lines[0] == "") {
                $out[] = strings.trimRight($first);
            } else {
                $out[] = $first + $lines[0];
            }
        } elseif ($lines[$k] == "") {
            $out[] = "";
        } else {
            $out[] = $rest + $lines[$k];
        }
    }
    return strings.join($out, "\n");
}

# mwQuoteLines prefixes every line with "> " (">" alone on an empty one).
func mwQuoteLines(s as string) as string {
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if ($line == "") {
            $out[] = ">";
        } else {
            $out[] = "> " + $line;
        }
    }
    return strings.join($out, "\n");
}

# --- text ------------------------------------------------------------------

# The characters mwText may write otherwise than as themselves, but for a
# space and U+E000: one regex pass finds them, and the runs between are
# copied whole.
def const MW_SPECIAL as string init '[\\`*\[\]<&~^_=!$\{\}#\n\r]';
# A single space between two characters that are not white space (MW_SPACE),
# written as a wrap marker. Matches do not overlap, so a space between two
# one-letter words needs a second pass; a marker never stands next to another
# space that may become one, so the second pass reads no marker as a word.
def const MW_BREAK_AT as string init '([^\t\n\x0b\f\r\x{85}\pZ]) ([^\t\n\x0b\f\r\x{85}\pZ])';
def const MW_BREAK_TO as string init '${1}' + MW_BREAK + '${2}';
# The longest piece mwTextPiece takes at once: it bounds the matches of one
# regex.findAll well below its cap (a sixteenth of it on jennifer-tiny).
def const MW_TEXT_CHUNK as int init 32768;

# mwText writes text so it reads back as itself: every character inline
# markup could take is escaped, a line end is an entity, and a single space
# between two words is a wrap marker. A real U+E000 is an entity, so the text
# is split at it, and a long text into chunks; mwTextPiece writes each with
# the characters around it.
func mwText(s as string, ctx as MwCtx) as string {
    if (len($s) <= MW_TEXT_CHUNK and not strings.contains($s, MW_BREAK)) {
        return mwTextPiece($s, $ctx, "", "");
    }
    def out as list of string init [];
    def parts as list of string init strings.split($s, MW_BREAK);
    for (def k in 0..len($parts)) {
        def p as string init $parts[$k];
        def before as string init "";
        def after as string init "";
        if ($k > 0) {
            $out[] = mwEntity(MW_BREAK);
            $before = MW_BREAK;
        }
        if ($k + 1 < len($parts)) {
            $after = MW_BREAK;
        }
        def n as int init len($p);
        def a as int init 0;
        while ($a < $n) {
            def b as int init $a + MW_TEXT_CHUNK;
            if ($b > $n) {
                $b = $n;
            }
            def bef as string init $before;
            def aft as string init $after;
            if ($a > 0) {
                $bef = $p[$a - 1..$a];
            }
            if ($b < $n) {
                $aft = $p[$b..$b + 1];
            }
            $out[] = mwTextPiece($p[$a..$b], $ctx, $bef, $aft);
            $a = $b;
        }
    }
    return strings.join($out, "");
}

# mwTextPiece is mwText of `s`, which holds no U+E000, between the characters
# `before` and `after` ("" at an end of the text). The rules that look at a
# neighbour (`_` between alphanumerics, `=` next to `=` or at an end, a final
# `!`) apply at the characters MW_SPECIAL finds only.
func mwTextPiece(s as string, ctx as MwCtx, before as string, after as string) as string {
    # Padded with its neighbours (a space for an end, which is white space
    # to the wrap rule) so the wrap pass sees them; the pads are not written.
    def pb as string init $before;
    def pa as string init $after;
    if ($pb == "") {
        $pb = " ";
    }
    if ($pa == "") {
        $pa = " ";
    }
    def t as string init $pb + $s + $pa;
    if (strings.contains($s, " ")) {
        $t = regex.replace(MW_BREAK_AT, regex.replace(MW_BREAK_AT, $t, MW_BREAK_TO), MW_BREAK_TO);
    }
    def last as int init len($t) - 1;
    def out as list of string init [];
    def from as int init 1;
    for (def m in regex.findAll(MW_SPECIAL, $t)) {
        def k as int init $m.start;
        if ($k == 0 or $k == $last) {
            continue;
        }
        if ($k > $from) {
            $out[] = $t[$from..$k];
        }
        $from = $k + 1;
        def c as string init $m.text;
        match ($c) {
            when "\\", "`", "*", "[", "]", "<", "&", "~", "^" { $out[] = "\\" + $c; }
            when "_", "=" {
                def bef as string init $before;
                def aft as string init $after;
                if ($k > 1) {
                    $bef = $t[$k - 1..$k];
                }
                if ($k < $last - 1) {
                    $aft = $t[$k + 1..$k + 2];
                }
                if ($c == "_" and mwIsAlnum($bef) and mwIsAlnum($aft)) {
                    $out[] = $c;
                } elseif ($c == "=" and $bef != "=" and $aft != "=" and $bef != "" and
                    $aft != "") {
                    $out[] = $c;
                } else {
                    $out[] = "\\" + $c;
                }
            }
            when "!" {
                if ($k == $last - 1 and $after == "") {
                    $out[] = "\\!";
                } else {
                    $out[] = $c;
                }
            }
            when "$" {
                if ($ctx.math or $ctx.myst) {
                    $out[] = "\\$";
                } else {
                    $out[] = $c;
                }
            }
            when '{' {
                if ($ctx.heading) {
                    $out[] = "&#123;";
                } else {
                    $out[] = '\{';
                }
            }
            when '}' {
                if ($ctx.heading) {
                    $out[] = "&#125;";
                } else {
                    $out[] = $c;
                }
            }
            when "#" {
                if ($ctx.heading) {
                    $out[] = "\\#";
                } else {
                    $out[] = $c;
                }
            }
            else { $out[] = mwEntity($c); }
        }
    }
    if ($from < $last) {
        $out[] = $t[$from..$last];
    }
    return strings.join($out, "");
}

# mwEscapeIn escapes the characters `set` names with a backslash, `&` too (an
# entity would be decoded), and writes a line end as an entity: a link's
# destination or title, a fence's info string.
func mwEscapeIn(s as string, set as string) as string {
    def out as list of string init [];
    for (def c in strings.chars($s)) {
        if ($c == "\\" or $c == "&" or strings.contains($set, $c)) {
            $out[] = "\\" + $c;
        } elseif ($c == "\n" or $c == "\r" or $c == MW_BREAK) {
            $out[] = mwEntity($c);
        } else {
            $out[] = $c;
        }
    }
    return strings.join($out, "");
}

# mwTicks is a run of backticks one longer than the longest in `s` (at least
# `least`).
func mwTicks(s as string, least as int) as string {
    def most as int init 0;
    for (def m in regex.findAll('`+', $s)) {
        if (len($m.text) > $most) {
            $most = len($m.text);
        }
    }
    if ($most + 1 > $least) {
        return strings.replicate("`", $most + 1);
    }
    return strings.replicate("`", $least);
}

# mwCodeSpan writes text as a code span, or "" when no code span holds it: a
# line end turns into a space, and the empty span does not exist.
func mwCodeSpan(s as string) as string {
    if ($s == "" or regex.matches('[\n\r\x{E000}]', $s)) {
        return "";
    }
    def fence as string init mwTicks($s, 1);
    def pad as bool init strings.startsWith($s, "`") or strings.endsWith($s, "`") or
        (strings.startsWith($s, " ") and strings.endsWith($s, " ") and strings.trim($s) != "");
    if ($pad) {
        return $fence + " " + $s + " " + $fence;
    }
    return $fence + $s + $fence;
}

# --- attributes ------------------------------------------------------------

# mwAttrList writes attributes as an attribute list, `{key="value" ...}` in
# key order, or returns "" with `ok` false when one cannot be written.
def struct MwAttrs {
    ok as bool,
    text as string,
    bad as string
};

func mwAttrList(attrs as map of string to string) as MwAttrs {
    def parts as list of string init [];
    for (def k in lists.sort(maps.keys($attrs))) {
        def v as string init $attrs[$k];
        if (not regex.matches(MW_ATTR_NAME, $k) or regex.matches('["{}\n\r$\x{E000}]', $v)) {
            return MwAttrs{ok: false, text: "", bad: $k};
        }
        $parts[] = $k + "=\"" + $v + "\"";
    }
    return MwAttrs{ok: true, text: '{' + strings.join($parts, " ") + '}', bad: ""};
}

# --- inline content ----------------------------------------------------------

# mwEdgeOf is the character the written form of `n` starts with, as far as
# the flanking rules care: a node's own markup, or the first character of a
# text.
func mwEdgeOf(n as doctree.Node, ctx as MwCtx) as string {
    match ($n.kind) {
        when "text" {
            # The first character written depends on the first two only.
            if (len($n.text) > 2) {
                return mwFirst(mwText($n.text[..2], $ctx));
            }
            return mwFirst(mwText($n.text, $ctx));
        }
        when "link" { return "["; }
        when "image" { return "!"; }
        when "line_break" { return "\\"; }
        when "html_inline" { return mwFirst($n.text); }
        when "footnote_ref" { return "["; }
        when "codespan" { return "`"; }
    }
    return MW_PUNCT;
}

# One way of writing a run up to a node: the last character written, the
# way it continues (an index into the previous node's ways) and the
# delimiter its styled node took ("" for another node).
def struct MwWay {
    last as string,
    from as int,
    delim as string
};

# mwIsStyled reports whether ns[k] is written between delimiters.
func mwIsStyled(n as doctree.Node, ctx as MwCtx) as bool {
    if ($ctx.o.hook != null and doctree.extensionName($n) != "") {
        return false;
    }
    if ($n.kind == "subscript" or $n.kind == "superscript") {
        return not $ctx.myst;
    }
    return lists.contains(["strong", "emphasis", "strikethrough", "highlight"], $n.kind);
}

# mwInlines writes a run of inline nodes; `prev` and `next` are the
# characters around the run (a space at a line's ends). A styled node's
# delimiter depends on what is written before it, so the run is written as a
# search over the ways of writing it: each node keeps one way per last
# character, in preference order (the first is the preferred delimiters
# taken one node at a time), and the first way that reaches the end wins.
func mwInlines(
    ns as list of doctree.Node,
    ctx as MwCtx,
    prev as string,
    next as string,
    at as string) as string {
    return mwInlinesFrom($ns, $ctx, $prev, $next, $at, 0);
}

# mwInlinesFrom is mwInlines of nodes that are the children of `at` from
# index `from` on (a run inside a body).
func mwInlinesFrom(
    ns as list of doctree.Node,
    ctx as MwCtx,
    prev as string,
    next as string,
    at as string,
    from as int) as string {
    def n as int init len($ns);
    def pieces as list of string init [];
    def inners as list of map of string to string init [];
    def ways as list of list of MwWay init [];
    def cur as list of MwWay init [MwWay{last: $prev, from: -1, delim: ""}];
    def lostBefore as int init channel.size($ctx.lost);
    # Line breaks after `real`, the last other node, end the run.
    def real as int init $n - 1;
    while ($next != "]" and $real >= 0 and $ns[$real].kind == "line_break") {
        $real = $real - 1;
    }
    for (def k in 0..$n) {
        def here as string init $at + "/children/{$k + $from}";
        def after as string init $next;
        if ($k + 1 < $n) {
            $after = mwEdgeOf($ns[$k + 1], $ctx);
        }
        def nw as list of MwWay init [];
        def seen as list of string init [];
        def inner as map of string to string init {};
        if (not mwIsStyled($ns[$k], $ctx)) {
            def before as string init "";
            if ($k > 0 and $ns[$k - 1].kind == "text") {
                $before = $ns[$k - 1].text;
            }
            def piece as string init mwInline($ns[$k], $before, $k > $real, $ctx, $after, $here);
            $pieces[] = $piece;
            for (def w in 0..len($cur)) {
                def last as string init $cur[$w].last;
                if ($piece != "") {
                    $last = mwTail($piece);
                }
                if (not lists.contains($seen, $last)) {
                    $seen[] = $last;
                    $nw[] = MwWay{last: $last, from: $w, delim: ""};
                }
            }
        } else {
            $pieces[] = "";
            mwStyledCheck($ns[$k], $ctx, $here);
            # The content is written once per delimiter tried. A second
            # delimiter is tried when the first fails, or when a styled node
            # follows (which may need this one to end in another character),
            # and only once on a path of nested runs, which bounds the work.
            def wantAll as bool init $k + 1 < $n and mwIsStyled($ns[$k + 1], $ctx);
            def failed as list of string init [];
            def errKind as string init "";
            def errMsg as string init "";
            def errAt as string init "";
            for (def w in 0..len($cur)) {
                for (def d in mwDelims($ns[$k].kind, $ctx)) {
                    def c as string init $d[..1];
                    if (lists.contains($seen, $c) or lists.contains($failed, $d) or
                        $cur[$w].last == $c or $after == $c) {
                        continue;
                    }
                    if (not maps.has($inner, $d)) {
                        def tried as int init len($inner) + len($failed);
                        if ($tried > 0 and ($ctx.alt > 0 or (len($nw) > 0 and not $wantAll))) {
                            continue;
                        }
                        def ic as MwCtx init $ctx;
                        $ic.probe = not $ctx.refuse;
                        if ($tried > 0) {
                            $ic.alt = $ctx.alt + 1;
                        }
                        try {
                            $inner[$d] = mwStyledInner($ns[$k], $ic, $d, $here);
                        } catch (e) {
                            if ($e.kind != "doctree" and $e.kind != MW_LOSS) {
                                throw $e;
                            }
                            $failed[] = $d;
                            if ($errKind == "") {
                                $errKind = $e.kind;
                                $errMsg = $e.message;
                                if ($e.kind == MW_LOSS) {
                                    def l as MwLoss init $e;
                                    $errAt = $l.at;
                                }
                            }
                            continue;
                        }
                    }
                    if (mwDelimFits($d, $inner[$d], $cur[$w].last, $after, $ctx)) {
                        $seen[] = $c;
                        $nw[] = MwWay{last: $c, from: $w, delim: $d};
                    }
                }
            }
            if (len($nw) == 0) {
                # What failed inside the content is the first cause.
                if ($errKind == MW_LOSS and $ctx.probe) {
                    throw MwLoss{kind: MW_LOSS, message: $errMsg, at: $errAt};
                }
                if ($errKind == MW_LOSS) {
                    # Written again to record all its losses.
                    mwStyledInner($ns[$k], $ctx, $failed[0], $here);
                } elseif ($errKind != "") {
                    throw Error{kind: $errKind, message: $errMsg};
                } elseif (channel.size($ctx.lost) == $lostBefore) {
                    # After another loss in the run the next pass decides: what
                    # is written before and after this node will change.
                    mwLose(
                        $ctx,
                        $here,
                        "no delimiter of this " + $ns[$k].kind +
                            " opens and closes where it stands");
                }
                $nw[] = MwWay{last: "", from: 0, delim: ""};
            }
        }
        $inners[] = $inner;
        $ways[] = $nw;
        $cur = $nw;
    }
    # The delimiters of the first way, from the last node back.
    def back as list of string init [];
    def w as int init 0;
    def k as int init $n - 1;
    while ($k >= 0) {
        $back[] = $ways[$k][$w].delim;
        $w = $ways[$k][$w].from;
        $k = $k - 1;
    }
    def out as list of string init [];
    for (def j in 0..$n) {
        def d as string init $back[$n - 1 - $j];
        if ($d == "") {
            $out[] = $pieces[$j];
        } else {
            $out[] = $d + $inners[$j][$d] + $d;
        }
    }
    return strings.join($out, "");
}

# mwDelims are the delimiters a styled run may take, the preferred first.
func mwDelims(kind as string, ctx as MwCtx) as list of string {
    match ($kind) {
        when "emphasis" { if ($ctx.o.emphasis == "_") {
            return ["_", "*"];
        }
        return ["*", "_"]; }
        when "strong" { if ($ctx.o.strong == "__") {
            return ["__", "**"];
        }
        return ["**", "__"]; }
        when "strikethrough" { return ["~~"]; }
        when "highlight" { return ["=="]; }
        when "subscript" { return ["~"]; }
        when "superscript" { return ["^"]; }
    }
    return [];
}

# mwFlanks applies CommonMark's flanking rules to a delimiter run of `c`
# between `before` and `after`: whether it can open (`opening`) or close.
func mwFlanks(c as string, before as string, after as string, opening as bool) as bool {
    def bs as bool init mwIsSpace($before);
    def as2 as bool init mwIsSpace($after);
    def bp as bool init mwIsPunct($before);
    def ap as bool init mwIsPunct($after);
    def left as bool init not $as2 and (not $ap or $bs or $bp);
    def right as bool init not $bs and (not $bp or $as2 or $ap);
    if ($c == "_") {
        if ($opening) {
            return $left and (not $right or $bp);
        }
        return $right and (not $left or $ap);
    }
    if ($opening) {
        return $left;
    }
    return $right;
}

# mwStyledCheck refuses a subscript or superscript Markdown cannot write.
func mwStyledCheck(n as doctree.Node, ctx as MwCtx, at as string) {
    if ($n.kind == "subscript" or $n.kind == "superscript") {
        if (len($n.children) != 1 or $n.children[0].kind != "text" or
            regex.matches('[\s\pZ]', $n.children[0].text)) {
            mwLose($ctx, $at, "markdown writes a " + $n.kind + " of text without spaces only");
        }
    }
}

# mwStyledInner writes the content of a styled run between delimiters `d`.
func mwStyledInner(n as doctree.Node, ctx as MwCtx, d as string, at as string) as string {
    def ic as MwCtx init $ctx;
    $ic.open[] = $d;
    def c as string init $d[..1];
    def inner as string init mwEdges(mwInlines($n.children, $ic, $c, $c, $at));
    if ($inner == "") {
        mwLose($ctx, $at, "an empty " + $n.kind + " cannot be written");
    }
    return $inner;
}

# mwDelimFits reports whether delimiters `d` around `inner`, between `prev`
# and `next`, open and close where they stand: they run into no neighbouring
# delimiter of the same character, and an opener that could also close does
# not stand inside an unmatched opener it would close instead (one of the
# same run length: the rule of three keeps `*` from closing `**`).
func mwDelimFits(
    d as string,
    inner as string,
    prev as string,
    next as string,
    ctx as MwCtx) as bool {
    def c as string init $d[..1];
    def first as string init mwFirst($inner);
    def last as string init mwTail($inner);
    if ($prev == $c or $next == $c or $first == $c or $last == $c) {
        return false;
    }
    if (not mwFlanks($c, $prev, $first, true) or not mwFlanks($c, $last, $next, false)) {
        return false;
    }
    if (mwFlanks($c, $prev, $first, false)) {
        if (lists.contains($ctx.open, $d)) {
            return false;
        }
    }
    return true;
}

# mwHasLink reports whether a link sits under `n`: links do not nest.
func mwHasLink(n as doctree.Node) as bool {
    for (def c in $n.children) {
        if ($c.kind == "link" or mwHasLink($c)) {
            return true;
        }
    }
    return false;
}

# mwTarget writes a link's or image's `(destination "title"){attrs}`.
func mwTarget(n as doctree.Node, ctx as MwCtx, at as string) as string {
    def dest as string init "(<" + mwEscapeIn($n.url, "<>$") + ">";
    if ($n.title != "") {
        $dest = $dest + " \"" + mwEscapeIn($n.title, "\"$") + "\"";
    }
    $dest = $dest + ")";
    if (len($n.attrs) == 0) {
        return $dest;
    }
    def al as MwAttrs init mwAttrList($n.attrs);
    if (not $al.ok) {
        mwLose($ctx, $at + "/attrs/" + $al.bad, "an attribute list cannot hold this attribute");
        return "";
    }
    return $dest + $al.text;
}

func mwLink(n as doctree.Node, ctx as MwCtx, at as string) as string {
    if ($ctx.link or mwHasLink($n)) {
        mwLose($ctx, $at, "a link cannot hold a link");
        return "";
    }
    def inner as MwCtx init $ctx;
    $inner.link = true;
    # A link's text is paired on its own: delimiters outside it do not reach in.
    $inner.open = [];
    def target as string init mwTarget($n, $ctx, $at);
    if ($target == "") {
        return "";
    }
    return "[" + mwInlines($n.children, $inner, "[", "]", $at) + "]" + $target;
}

func mwImage(n as doctree.Node, ctx as MwCtx, at as string) as string {
    def target as string init mwTarget($n, $ctx, $at);
    if ($target == "") {
        return "";
    }
    return "![" + mwUnbreak(mwText($n.text, $ctx)) + "]" + $target;
}

# mwRole writes a MyST role, `{name}` and a code span.
func mwRole(name as string, content as string, ctx as MwCtx, at as string) as string {
    def span as string init mwCodeSpan($content);
    if ($span == "") {
        mwLose($ctx, $at, "a role cannot hold this text");
        return "";
    }
    return '{' + $name + '}' + $span;
}

# mwPlainText is the text of a node holding one text node (or none), or
# false in `ok`: a role's content is plain text.
def struct MwPlain {
    ok as bool,
    text as string
};

func mwPlain(n as doctree.Node) as MwPlain {
    if (len($n.children) == 0) {
        return MwPlain{ok: true, text: ""};
    }
    if (len($n.children) == 1 and $n.children[0].kind == "text" and
        len($n.children[0].attrs) == 0) {
        return MwPlain{ok: true, text: $n.children[0].text};
    }
    return MwPlain{ok: false, text: ""};
}

# mwMathInline writes inline maths: `$...$` (or `$$...$$` when the TeX starts
# or ends with a space or a digit follows) in Markdown, the `{math}` role in
# MyST.
func mwMathInline(n as doctree.Node, ctx as MwCtx, next as string, at as string) as string {
    if ($ctx.myst) {
        return mwRole("math", $n.text, $ctx, $at);
    }
    def t as string init $n.text;
    def bad as bool init $t == "" or regex.matches('[\n\r\x{E000}]', $t);
    if (not $bad) {
        # An unescaped `$` would close it.
        def cs as list of string init strings.chars($t);
        def k as int init 0;
        while ($k < len($cs)) {
            if ($cs[$k] == "\\") {
                $k = $k + 2;
                continue;
            }
            if ($cs[$k] == "$") {
                $bad = true;
            }
            $k = $k + 1;
        }
        if (mwLast($t) == "\\") {
            $bad = true;
        }
    }
    if ($bad) {
        mwLose($ctx, $at, "markdown maths cannot hold this TeX");
        return "";
    }
    if (mwIsSpace(mwFirst($t)) or mwIsSpace(mwLast($t)) or regex.matches('^[0-9]$', $next)) {
        return "$$" + $t + "$$";
    }
    return "$" + $t + "$";
}

# mwInline writes the inline node `n` before `next`. `prevText` is the text of
# the node before it when that is a text node, `last` whether nothing but line
# breaks follows in a run that does not end a link's text.
# It takes the node, not the run and an index: it reaches the caller's hook,
# so a list passed to it would be copied at every call.
func mwInline(
    n as doctree.Node,
    prevText as string,
    last as bool,
    ctx as MwCtx,
    next as string,
    at as string) as string {
    if ($ctx.o.hook != null and doctree.extensionName($n) != "") {
        return mwHook($n, $ctx);
    }
    match ($n.kind) {
        when "text" { return mwText($n.text, $ctx); }
        when "strong", "emphasis", "strikethrough", "highlight" {
            mwFail($ctx.where, "internal: a styled run is written by mwInlines");
        }
        when "subscript", "superscript" {
            if ($ctx.myst) {
                def pt as MwPlain init mwPlain($n);
                if (not $pt.ok) {
                    mwLose($ctx, $at, "a role holds plain text only");
                    return "";
                }
                return mwRole(
                    strings.replace(strings.replace($n.kind, "script", ""), "super", "sup"),
                    $pt.text,
                    $ctx,
                    $at);
            }
            mwFail($ctx.where, "internal: a styled run is written by mwInlines");
        }
        when "codespan" {
            if ($ctx.myst and regex.matches('\{[A-Za-z][A-Za-z0-9_:+.-]*\}$', $prevText)) {
                mwLose($ctx, $at, 'myst reads a code span after {name} as a role');
                return "";
            }
            if ($ctx.myst and maps.has($n.attrs, "class") and $n.attrs["class"] == "kbd") {
                return mwRole("kbd", $n.text, $ctx, $at);
            }
            def span as string init mwCodeSpan($n.text);
            if ($span == "") {
                mwLose($ctx, $at, "a code span cannot hold this text");
            }
            return $span;
        }
        when "link" { return mwLink($n, $ctx, $at); }
        when "image" { return mwImage($n, $ctx, $at); }
        when "line_break" {
            # At the end of a run, it ends a block or a styled run (whose
            # closer a line end before it keeps from closing).
            if ($ctx.cell or ($ctx.heading and $ctx.o.headingStyle != "setext") or $last) {
                mwLose($ctx, $at, "a line break cannot be written here");
                return "";
            }
            return "\\\n";
        }
        when "html_inline" {
            if (strings.contains($n.text, MW_BREAK)) {
                mwLose($ctx, $at, "raw inline HTML cannot hold U+E000");
                return "";
            }
            return $n.text;
        }
        when "footnote_ref" {
            if (not regex.matches('^[^\]\s\x{E000}]+$', $n.text)) {
                mwLose($ctx, $at, "a footnote label cannot hold this text");
                return "";
            }
            return "[^" + $n.text + "]";
        }
        when "math_inline" { return mwMathInline($n, $ctx, $next, $at); }
        when "abbr" {
            def pa as MwPlain init mwPlain($n);
            if (not $pa.ok or $pa.text == "") {
                mwLose($ctx, $at, "an abbreviation holds plain text only");
                return "";
            }
            if ($n.title == "") {
                return mwRole("abbr", $pa.text, $ctx, $at);
            }
            return mwRole("abbr", $pa.text + " (" + $n.title + ")", $ctx, $at);
        }
        when "span" {
            def ps as MwPlain init mwPlain($n);
            def cls as string init doctree.attr($n, "class");
            if (not $ps.ok or ($cls != "guilabel" and $cls != "menuselection") or
                len($n.attrs) != 1) {
                mwLose($ctx, $at, "myst writes a span of class guilabel or menuselection only");
                return "";
            }
            return mwRole($cls, $ps.text, $ctx, $at);
        }
        when "ref" {
            def id as string init $n.url[1..];
            if (len($n.children) == 0) {
                return mwRole("ref", $id, $ctx, $at);
            }
            def pr as MwPlain init mwPlain($n);
            if (not $pr.ok or strings.trim($pr.text) != $pr.text or $pr.text == "" or
                regex.matches('[<>]', $pr.text)) {
                mwLose($ctx, $at, "a reference shows plain text only");
                return "";
            }
            return mwRole("ref", $pr.text + " <" + $id + ">", $ctx, $at);
        }
    }
    mwLose($ctx, $at, "a " + $n.kind + " cannot be written here");
    return "";
}

# mwHook writes an extension node through the caller's hook.
func mwHook(n as doctree.Node, ctx as MwCtx) as string {
    def f as func(doctree.Node) as string init $ctx.o.hook;
    return $f($n);
}

# mwRun writes the inline content of a paragraph-like block: wrapped lines
# whose starts and ends read as text.
func mwRun(ns as list of doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    return mwRunFrom($ns, $ctx, $at, 0, $width);
}

# mwRunFrom is mwRun of the children of `at` from index `from` on.
func mwRunFrom(
    ns as list of doctree.Node,
    ctx as MwCtx,
    at as string,
    from as int,
    width as int) as string {
    def raw as string init mwInlinesFrom($ns, $ctx, " ", " ", $at, $from);
    return mwFixLines(mwWrap($raw, $width), $ctx.myst);
}

# --- blocks ----------------------------------------------------------------

# mwInnerWidth is the width left for content indented `used` columns.
func mwInnerWidth(width as int, used as int) as int {
    if ($width <= 0) {
        return 0;
    }
    if ($width - $used < 20) {
        return 20;
    }
    return $width - $used;
}

func mwIsInline(n as doctree.Node) as bool {
    return lists.contains(
        [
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
        ],
        $n.kind);
}

# mwBlocks writes blocks separated by blank lines. A run of inline nodes
# among them is written as a paragraph (which reads back as one).
func mwBlocks(ns as list of doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    def parts as list of string init [];
    def prevList as string init "";
    def alt as bool init false;
    def run as list of doctree.Node init [];
    def runFrom as int init 0;
    def k as int init 0;
    for (def b in $ns) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if (mwIsInline($b)) {
            if (len($run) == 0) {
                $runFrom = $k - 1;
            }
            $run[] = $b;
            continue;
        }
        if (len($run) > 0) {
            $parts[] = mwRunFrom($run, $ctx, $at, $runFrom, $width);
            $run = [];
            $prevList = "";
        }
        # Two lists of a kind in a row are told apart by their markers.
        def kindNow as string init "";
        if ($b.kind == "list") {
            $kindNow = "u";
            if ($b.ordered) {
                $kindNow = "o";
            }
            if ($kindNow == $prevList) {
                $alt = not $alt;
            } else {
                $alt = false;
            }
        }
        $prevList = $kindNow;
        if ($b.kind == "definition_list" and $k > 1 and
            $ns[$k - 2].kind == "definition_list") {
            mwLose($ctx, $here, "two definition lists in a row read as one");
        }
        def s as string init mwBlock($b, $ctx, $here, $width, $alt);
        if ($s != "") {
            $parts[] = $s;
        } else {
            mwEmpty($b, $ctx, $here);
        }
    }
    if (len($run) > 0) {
        $parts[] = mwRunFrom($run, $ctx, $at, $runFrom, $width);
    }
    return strings.join($parts, "\n\n");
}

# mwEmpty refuses a block that wrote nothing: nothing reads back as nothing.
# What a hook writes is its own.
func mwEmpty(b as doctree.Node, ctx as MwCtx, at as string) {
    if (doctree.extensionName($b) == "" or $ctx.o.hook == null) {
        mwLose($ctx, $at, "an empty " + $b.kind + " cannot be written");
    }
}

# mwLabel is the MyST target line that gives a block its `id`, or "" when it
# has none. An id that is not a valid label would come back as a slug of it.
func mwLabel(n as doctree.Node, ctx as MwCtx, at as string) as string {
    if (not $ctx.myst or not maps.has($n.attrs, "id")) {
        return "";
    }
    def id as string init $n.attrs["id"];
    if (not regex.matches('^[A-Za-z][A-Za-z0-9_:.-]*$', $id)) {
        mwLose($ctx, $at + "/attrs/id", "a MyST label cannot be this id");
        return "";
    }
    return "(" + $id + ")=\n\n";
}

# mwBlock writes one block. `alt` picks the other list marker.
func mwBlock(n as doctree.Node, ctx as MwCtx, at as string, width as int, alt as bool) as string {
    if (doctree.extensionName($n) != "" and $ctx.o.hook != null) {
        return mwHook($n, $ctx);
    }
    if ($ctx.myst) {
        # A footnote's id comes from its label.
        if ($n.kind != "heading" and $n.kind != "footnote" and maps.has($n.attrs, "id")) {
            def label as string init mwLabel($n, $ctx, $at);
            def bare as doctree.Node init $n;
            $bare.attrs = maps.without($n.attrs, ["id"]);
            def body as string init mwBlockBody($bare, $ctx, $at, $width, $alt);
            return $label + $body;
        }
    }
    return mwBlockBody($n, $ctx, $at, $width, $alt);
}

func mwBlockBody(
    n as doctree.Node,
    ctx as MwCtx,
    at as string,
    width as int,
    alt as bool) as string {
    match ($n.kind) {
        when "paragraph" {
            if ($ctx.myst and len($n.children) > 0 and $n.children[0].kind == "text" and
                regex.matches('^\(([^()\s][^()]*)\)=(?:\s+|$)', $n.children[0].text)) {
                mwLose($ctx, $at, "myst reads (label)= opening a paragraph as a target");
                return "";
            }
            return mwRun($n.children, $ctx, $at, $width);
        }
        when "heading" { return mwHeading($n, $ctx, $at); }
        when "code" { return mwCode($n, $ctx, $at); }
        when "math" { return mwMath($n, $ctx, $at); }
        when "thematic_break" { return "***"; }
        when "html_block" { return mwHtml($n, $ctx, $at); }
        when "page_break" { return "<!-- pagebreak -->"; }
        when "list" { return mwList($n, $ctx, $at, $width, $alt); }
        when "definition_list" { return mwDefList($n, $ctx, $at, $width); }
        when "table" { return mwTable($n, $ctx, $at); }
        when "quote" {
            if ($ctx.myst and maps.has($n.attrs, "class")) {
                return mwDirective($n, $ctx, $at, $width);
            }
            return mwQuoteLines(mwBlocks($n.children, $ctx, $at, mwInnerWidth($width, 2)));
        }
        when "admonition" { return mwAdmonition($n, $ctx, $at, $width); }
        when "footnote" { return mwFootnote($n, $ctx, $at, $width); }
        when "figure", "topic", "rubric", "container", "toc" {
            if ($ctx.myst) {
                return mwDirective($n, $ctx, $at, $width);
            }
        }
    }
    mwLose($ctx, $at, "a " + $n.kind + " cannot be written here");
    return "";
}

func mwHeading(n as doctree.Node, ctx as MwCtx, at as string) as string {
    def hc as MwCtx init $ctx;
    $hc.heading = true;
    def label as string init "";
    def attrs as map of string to string init $n.attrs;
    if ($ctx.myst and maps.has($attrs, "id") and
        regex.matches('^[A-Za-z][A-Za-z0-9_:.-]*$', $attrs["id"])) {
        $label = "(" + $attrs["id"] + ")=\n\n";
        $attrs = maps.without($attrs, ["id"]);
    }
    def tail as string init "";
    if (len($attrs) > 0) {
        def al as MwAttrs init mwAttrList($attrs);
        if (not $al.ok) {
            mwLose($ctx, $at + "/attrs/" + $al.bad, "an attribute list cannot hold this attribute");
            return "";
        }
        $tail = " " + $al.text;
    }
    def body as string init mwUnbreak(mwInlines($n.children, $hc, " ", " ", $at));
    if ($ctx.o.headingStyle == "setext" and $n.level <= 2 and $body != "") {
        def mark as string init "===";
        if ($n.level == 2) {
            $mark = "---";
        }
        return $label + mwFixLines($body, $ctx.myst) + $tail + "\n" + $mark;
    }
    $body = mwEdges($body);
    if ($body == "") {
        return $label + strings.replicate("#", $n.level) + $tail;
    }
    return $label + strings.replicate("#", $n.level) + " " + $body + $tail;
}

# mwHtml writes raw HTML as it is; in MyST text that would not read back as one
# HTML block goes into a `{raw}` directive.
func mwHtml(n as doctree.Node, ctx as MwCtx, at as string) as string {
    if (not $ctx.myst) {
        return $n.text;
    }
    def got as list of doctree.Node init mwReread($n.text, false, false).children;
    if (len($got) == 1 and $got[0].kind == "html_block" and $got[0].text == $n.text) {
        return $n.text;
    }
    if ($n.text == "" or strings.startsWith($n.text, ":") or strings.startsWith($n.text, "---") or
        regex.matches('^\s*\n|\n\s*$', $n.text)) {
        mwLose($ctx, $at, "a raw directive cannot hold this HTML");
        return "";
    }
    return mwFenced(mwFenceFor($n.text, "`"), '{raw} html', $n.text);
}

# mwFenceFor is a fence of `ch` longer than any run of it that opens a line
# of `text` (at least three).
func mwFenceFor(text as string, ch as string) as string {
    def most as int init 2;
    for (def line in strings.split($text, "\n")) {
        def t as string init strings.trimLeft($line);
        def k as int init 0;
        while ($k < len($t) and $t[$k..$k + 1] == $ch) {
            $k = $k + 1;
        }
        if ($k > $most) {
            $most = $k;
        }
    }
    return strings.replicate($ch, $most + 1);
}

func mwFenced(fence as string, info as string, text as string) as string {
    if ($text == "") {
        return $fence + $info + "\n" + $fence;
    }
    return $fence + $info + "\n" + $text + "\n" + $fence;
}

func mwCode(n as doctree.Node, ctx as MwCtx, at as string) as string {
    def info as string init $n.lang;
    def hasInfo as bool init maps.has($n.attrs, "info");
    if ($hasInfo) {
        $info = $n.attrs["info"];
    }
    if ($ctx.myst and $n.lang != "" and not $hasInfo and strings.lower($n.lang) == $n.lang and
        not strings.startsWith($n.text, ":") and not strings.startsWith($n.text, "---") and
        strings.trim($n.text) == $n.text) {
        # A directive gives a code block a language without an info string. It
        # reads the language in lowercase, options at the start of the text and
        # the text trimmed; other blocks take a plain fence.
        return mwFenced(mwFenceFor($n.text, "`"), '{code-block} ' + $n.lang, $n.text);
    }
    if ($ctx.myst and strings.startsWith($info, '{')) {
        mwLose($ctx, $at, 'myst reads a code block whose info opens with { as a directive');
        return "";
    }
    def ch as string init "`";
    if (strings.contains($info, "`")) {
        $ch = "~";
    }
    if (regex.matches('[\n\r]', $info) or strings.trim($info) != $info) {
        mwLose($ctx, $at, "a fence's info string cannot hold this");
        return "";
    }
    def esc as string init mwEscapeIn($info, "");
    return mwFenced(mwFenceFor($n.text, $ch), $esc, $n.text);
}

func mwMath(n as doctree.Node, ctx as MwCtx, at as string) as string {
    if ($ctx.myst) {
        if (regex.matches('(^|\n)[ \t]*(\n|$)', $n.text) or strings.startsWith($n.text, ":") or
            strings.startsWith($n.text, "---")) {
            mwLose($ctx, $at, "a math directive cannot hold this TeX");
            return "";
        }
        return mwFenced(mwFenceFor($n.text, "`"), '{math}', $n.text);
    }
    for (def line in strings.split($n.text, "\n")) {
        if (regex.matches('^\s*\$\$', $line)) {
            mwLose($ctx, $at, "a $$ block cannot hold a line opening with $$");
            return "";
        }
    }
    if ($n.text == "") {
        return "$$\n$$";
    }
    return "$$\n" + $n.text + "\n$$";
}

# mwHasKid reports whether a list item holds a paragraph (a loose list), or
# with `inline` inline content (a tight one).
func mwHasKid(n as doctree.Node, inline as bool) as bool {
    for (def c in $n.children) {
        if (($inline and mwIsInline($c)) or (not $inline and $c.kind == "paragraph")) {
            return true;
        }
    }
    return false;
}

# mwRunsInto reports whether block `b`, written on the line after `a`, would be
# read as a part of `a`.
func mwRunsInto(a as doctree.Node, b as doctree.Node) as bool {
    if ($a.kind == "html_block") {
        return not regex.matches(MW_SHUT_HTML, $a.text);
    }
    def quotes as list of string init ["quote", "admonition"];
    if ($a.kind != "table" and $a.kind != "list" and not lists.contains($quotes, $a.kind)) {
        return false;
    }
    if (mwEndsShut($a)) {
        return false;
    }
    if (lists.contains($quotes, $a.kind) and not lists.contains($quotes, $b.kind) and
        len($a.children) > 0 and mwEndsShut($a.children[len($a.children) - 1])) {
        return false;
    }
    if ($b.kind == "html_block" and regex.matches(MW_SHUT_HTML, $b.text)) {
        return false;
    }
    return $b.kind == "table" or $b.kind == "definition_list" or $b.kind == "html_block" or
        (lists.contains($quotes, $a.kind) and lists.contains($quotes, $b.kind));
}

# MW_SHUT_HTML is an HTML block that ends at a closer of its own (CommonMark's
# kinds 1 to 5), not at a blank line.
def const MW_SHUT_HTML as string init '^\s*<(?:[!?]|(?i:script|pre|style|textarea)(?:[\s>]|$))';

# MW_START is an ordered list's first number as Markdown writes one.
def const MW_START as string init '^(?:0|[1-9][0-9]{0,8})$';
def const MW_MAX_NUMBER as int init 999999999;

# mwMarker is the marker of item `k` of a list.
func mwMarker(n as doctree.Node, ctx as MwCtx, k as int, alt as bool) as string {
    if ($n.ordered) {
        def start as int init 1;
        if (maps.has($n.attrs, "start")) {
            $start = convert.toInt($n.attrs["start"]);
        }
        if ($alt) {
            return "{$start + $k})";
        }
        return "{$start + $k}.";
    }
    def bullets as list of string init ["-", "*", "+"];
    def b as string init $ctx.o.bullet;
    if (not $alt) {
        return $b;
    }
    for (def o in $bullets) {
        if ($o != $b) {
            return $o;
        }
    }
    return $b;
}

# mwItem writes a list item's content under its marker. `firstAlt` is the
# marker choice of a list that opens the item (on the marker's line).
func mwItem(
    item as doctree.Node,
    ctx as MwCtx,
    at as string,
    width as int,
    loose as bool,
    canLoosen as bool,
    firstAlt as bool) as string {
    def taskMark as string init "";
    if (doctree.attr($item, "task") == "true") {
        $taskMark = "[ ]";
        if (doctree.attr($item, "checked") == "true") {
            $taskMark = "[x]";
        }
    }
    def parts as list of string init [];
    def k as int init 0;
    def seenBlock as bool init false;
    def run as list of doctree.Node init [];
    def runFrom as int init 0;
    def prevList as string init "";
    def alt as bool init false;
    def lastBlock as doctree.Node;
    for (def c in $item.children) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if (mwIsInline($c)) {
            if ($loose or ($seenBlock and (len($run) == 0 and not mwEndsShut($lastBlock)))) {
                mwLose($ctx, $here, "this item's inline content cannot be written");
                continue;
            }
            $prevList = "";
            if (len($run) == 0) {
                $runFrom = $k - 1;
            }
            $run[] = $c;
            continue;
        }
        if (len($run) > 0) {
            $parts[] = mwRunFrom($run, $ctx, $at, $runFrom, $width);
            $run = [];
        }
        if ($c.kind == "definition_list" and $k > 1 and
            $item.children[$k - 2].kind == "definition_list") {
            mwLose($ctx, $here, "two definition lists in a row read as one");
        }
        $seenBlock = true;
        $lastBlock = $c;
        # Two lists of a kind in a row are told apart by their markers.
        def kindNow as string init "";
        if ($c.kind == "list") {
            $kindNow = "u";
            if ($c.ordered) {
                $kindNow = "o";
            }
            if ($k == 1) {
                $alt = $firstAlt;
            } elseif ($kindNow == $prevList) {
                $alt = not $alt;
            } else {
                $alt = false;
            }
        }
        $prevList = $kindNow;
        def s as string init mwBlock($c, $ctx, $here, $width, $alt);
        if ($s == "") {
            mwEmpty($c, $ctx, $here);
        }
        if ($s != "") {
            if (not $loose and $k > 1 and len($parts) > 0 and
                mwRunsInto($item.children[$k - 2], $c)) {
                # A blank line parts them. It makes the list loose, which only
                # shows in an item with inline content.
                # Whether an HTML block interrupts is left to the check that
                # reads the output back.
                if (not $canLoosen and $c.kind != "html_block") {
                    mwLose($ctx, $here, "this block would run into the one before it");
                    return "";
                }
                if ($canLoosen) {
                    $s = "\n" + $s;
                }
            }
            $parts[] = $s;
        }
    }
    if (len($run) > 0) {
        $parts[] = mwRunFrom($run, $ctx, $at, $runFrom, $width);
    }
    def sep as string init "\n";
    if ($loose) {
        $sep = "\n\n";
    }
    if ($taskMark != "") {
        def startsText as bool init len($item.children) > 0 and
            (mwIsInline($item.children[0]) or $item.children[0].kind == "paragraph");
        if ($startsText) {
            $parts[0] = $taskMark + " " + $parts[0];
        } else {
            $parts = lists.concat([$taskMark], $parts);
        }
    }
    return strings.join($parts, $sep);
}

# mwEndsShut reports whether a block in a tight item takes no lazy line after
# it, so that inline content can follow it on the next line: a heading, a
# break, a code block, a definition list, or a list whose last item is empty
# or ends so.
func mwEndsShut(b as doctree.Node) as bool {
    match ($b.kind) {
        when "heading", "thematic_break", "code", "definition_list" { return true; }
        when "list" {
            if (len($b.children) == 0) {
                return false;
            }
            def last as doctree.Node init $b.children[len($b.children) - 1];
            def n as int init len($last.children);
            return $n == 0 or
                (not mwIsInline($last.children[$n - 1]) and
                mwEndsShut($last.children[$n - 1]));
        }
    }
    return false;
}

# MW_BREAK_LINE_RE matches a thematic break: a line markers stacked on one
# line (`- - -`) must not form.
def const MW_BREAK_LINE_RE as string init '^ {0,3}(?:(?:- *){3,}|(?:\* *){3,}|(?:_ *){3,})$';

func mwList(n as doctree.Node, ctx as MwCtx, at as string, width as int, alt as bool) as string {
    if ($n.ordered and maps.has($n.attrs, "start")) {
        def first as string init $n.attrs["start"];
        if (not regex.matches(MW_START, $first) or
            convert.toInt($first) + len($n.children) - 1 > MW_MAX_NUMBER) {
            mwLose(
                $ctx,
                $at + "/attrs/start",
                "a list number is 0 to {MW_MAX_NUMBER}, without leading zeros");
            return "";
        }
    }
    def loose as bool init false;
    def canLoosen as bool init true;
    for (def item in $n.children) {
        if (mwHasKid($item, false)) {
            $loose = true;
        }
        if (mwHasKid($item, true)) {
            $canLoosen = false;
        }
    }
    def items as list of string init [];
    def k as int init 0;
    for (def item in $n.children) {
        def marker as string init mwMarker($n, $ctx, $k, $alt);
        def pad as string init strings.replicate(" ", len($marker) + 1);
        def body as string init mwItem(
            $item,
            $ctx,
            $at + "/children/{$k}",
            mwInnerWidth($width, len($pad)),
            $loose,
            $canLoosen,
            false);
        def written as string init mwIndent($body, $marker + " ", $pad);
        if (regex.matches(MW_BREAK_LINE_RE, strings.split($written, "\n")[0])) {
            # Empty items nested on one line: the inner list takes the other
            # marker.
            $body = mwItem(
                $item,
                $ctx,
                $at + "/children/{$k}",
                mwInnerWidth($width, len($pad)),
                $loose,
                $canLoosen,
                true);
            $written = mwIndent($body, $marker + " ", $pad);
        }
        $items[] = $written;
        $k = $k + 1;
    }
    if ($loose) {
        return strings.join($items, "\n\n");
    }
    return strings.join($items, "\n");
}

func mwDefList(n as doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    def parts as list of string init [];
    def k as int init 0;
    # The pointer of a term that has no definition yet, "" for none.
    def open as string init "";
    for (def c in $n.children) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if ($c.kind == "def_term") {
            if ($open != "") {
                mwLose($ctx, $open, "a term needs a definition after it");
            }
            $open = $here;
            def term as string init mwRun($c.children, $ctx, $here, 0);
            if (strings.contains($term, "\n") or $term == "") {
                mwLose($ctx, $here, "a term is written on one line");
            }
            $parts[] = $term;
            continue;
        }
        if ($k == 1) {
            mwLose($ctx, $here, "a definition needs a term before it");
        }
        $open = "";
        if (len($c.children) == 1 and $c.children[0].kind == "paragraph") {
            mwLose(
                $ctx,
                $here,
                "a definition holding one paragraph reads back as its inline content");
        }
        def body as string init mwBlocks($c.children, $ctx, $here, mwInnerWidth($width, 2));
        $parts[] = mwIndent($body, ": ", "  ");
    }
    if ($open != "") {
        mwLose($ctx, $open, "a term needs a definition after it");
    }
    return strings.join($parts, "\n");
}

# mwAlign is a delimiter cell for an alignment.
func mwAlign(align as string) as string {
    match ($align) {
        when "left" { return ":---"; }
        when "right" { return "---:"; }
        when "center" { return ":---:"; }
    }
    return "---";
}

func mwSameAlign(a as string, b as string) as bool {
    def x as string init $a;
    def y as string init $b;
    if ($x == "none") {
        $x = "";
    }
    if ($y == "none") {
        $y = "";
    }
    return $x == $y;
}

func mwTable(n as doctree.Node, ctx as MwCtx, at as string) as string {
    if (len($n.children) == 0 or len($n.children[0].children) == 0) {
        mwLose($ctx, $at, "a table needs a header row with cells");
        return "";
    }
    def cols as int init len($n.children[0].children);
    def cc as MwCtx init $ctx;
    $cc.cell = true;
    def lines as list of string init [];
    def r as int init 0;
    for (def row in $n.children) {
        def rowAt as string init $at + "/children/{$r}";
        if (len($row.children) != $cols) {
            mwLose($ctx, $rowAt, "every row of a markdown table has the header's cells");
            $r = $r + 1;
            continue;
        }
        def cells as list of string init [];
        def c as int init 0;
        for (def cell in $row.children) {
            def cellAt as string init $rowAt + "/children/{$c}";
            if (not mwSameAlign($cell.align, $n.children[0].children[$c].align)) {
                mwLose($ctx, $cellAt + "/align", "a markdown table aligns whole columns");
            }
            $c = $c + 1;
            def inline as bool init true;
            for (def x in 0..len($cell.children)) {
                if (not mwIsInline($cell.children[$x])) {
                    mwLose(
                        $ctx,
                        $cellAt + "/children/{$x}",
                        "a markdown table cell holds inline content only");
                    $inline = false;
                }
            }
            if (not $inline) {
                continue;
            }
            def s as string init mwEdges(mwUnbreak(mwInlines(
                $cell.children,
                $cc,
                " ",
                " ",
                $cellAt)));
            $cells[] = strings.replace($s, "|", "\\|");
        }
        $lines[] = "| " + strings.join($cells, " | ") + " |";
        if ($r == 0) {
            def delims as list of string init [];
            for (def hc in $row.children) {
                $delims[] = mwAlign($hc.align);
            }
            $lines[] = "| " + strings.join($delims, " | ") + " |";
        }
        $r = $r + 1;
    }
    def text as string init strings.join($lines, "\n");
    if ($ctx.myst and $n.title != "") {
        if (not mwArgOk($n.title)) {
            mwLose($ctx, $at + "/title", "a table directive's title is one trimmed line");
        }
        return mwDirectiveText("table", $n.title, [], $text);
    }
    return $text;
}

func mwAdmonition(n as doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    # A MyST directive's content has footnotes of its own, an alert's are the
    # document's.
    if (lists.contains(MW_ALERTS, $n.lang) and len($n.attrs) == 0 and
        not ($ctx.myst and mwHas($n, ["footnote"]))) {
        if (strings.contains($n.title, "\n") or strings.trim($n.title) != $n.title) {
            mwLose($ctx, $at + "/title", "an alert's title is one trimmed line");
            return "";
        }
        def head as string init "[!" + strings.upper($n.lang) + "]";
        if ($n.title != "") {
            $head = $head + " " + $n.title;
        }
        def body as string init mwBlocks($n.children, $ctx, $at, mwInnerWidth($width, 2));
        if ($body == "") {
            return mwQuoteLines($head);
        }
        return mwQuoteLines($head + "\n\n" + $body);
    }
    if ($ctx.myst) {
        return mwDirective($n, $ctx, $at, $width);
    }
    mwLose(
        $ctx,
        $at,
        "markdown writes an alert of kind note, tip, important, warning or caution only");
    return "";
}

func mwFootnote(n as doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    def label as string init doctree.attr($n, "label");
    if (not regex.matches('^[^\]\s]+$', $label)) {
        mwLose($ctx, $at + "/attrs/label", "a footnote label cannot hold this text");
        return "";
    }
    def body as string init mwBlocks($n.children, $ctx, $at, mwInnerWidth($width, 4));
    if ($body == "") {
        mwLose($ctx, $at, "a footnote needs content");
        return "";
    }
    return mwIndent($body, "[^" + $label + "]: ", "    ");
}

# --- MyST directives -----------------------------------------------------

# mwSlug is the slug the MyST reader makes of a title (`admonition` kinds).
func mwSlug(title as string) as string {
    def s as string init regex.replace('[^a-z0-9]+', strings.lower($title), "-");
    $s = regex.replace('^[^a-z]+', $s, "");
    $s = regex.replace('-+$', $s, "");
    if ($s == "") {
        return "section";
    }
    return $s;
}

# mwClassOk reports whether a class reads back as itself through a directive's
# `:class:` (the reader lowercases each word and squeezes the rest to `-`).
func mwClassOk(cls as string) as bool {
    for (def w in strings.split($cls, " ")) {
        if (not regex.matches('^[a-z](?:[a-z0-9-]*[a-z0-9])?$', $w) or strings.contains($w, "--")) {
            return false;
        }
    }
    return $cls != "";
}

# mwArgOk reports whether text is a directive argument that reads back as it is.
func mwArgOk(s as string) as bool {
    return $s != "" and strings.trim($s) == $s and not regex.matches('[\n\r`]', $s);
}

# mwDirective writes a MyST directive for a block markdown lacks.
func mwDirective(n as doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    def name as string init "";
    def arg as string init "";
    def options as list of string init [];
    def body as string init "";
    def allowed as list of string init [];
    match ($n.kind) {
        when "admonition" {
            if ($n.title == "" and lists.contains(MW_DIRECTIVE_ADMONITIONS, $n.lang)) {
                $name = $n.lang;
            } elseif ($n.lang == "seealso" and $n.title == "See also") {
                $name = "seealso";
            } elseif ($n.title != "" and mwSlug($n.title) == $n.lang and mwArgOk($n.title)) {
                $name = "admonition";
                $arg = $n.title;
            } else {
                mwLose($ctx, $at, "myst cannot write this admonition's kind and title");
                return "";
            }
            if (len($n.children) == 0) {
                mwLose($ctx, $at, "a myst admonition needs content");
                return "";
            }
            $body = mwBlocks($n.children, $ctx, $at, $width);
            $allowed = ["class"];
        }
        when "topic" {
            def cls as string init doctree.attr($n, "class");
            def deep as int init mwListDepth($n);
            def toc as bool init $cls == "contents" or strings.startsWith($cls, "contents ");
            if ($toc and $n.title == "" and $deep > 0) {
                # A local contents list; the reader makes its links again.
                $options[] = ":local:";
                $options[] = ":depth: {$deep}";
                if ($cls != "contents") {
                    $options[] = ":class: " + $cls[len("contents ")..];
                }
                return mwDirectiveText("contents", "", $options, "");
            }
            if (not mwArgOk($n.title)) {
                mwLose($ctx, $at + "/title", "a topic directive needs a one-line title");
                return "";
            }
            $name = "topic";
            $arg = $n.title;
            if ($cls == "sidebar") {
                $name = "sidebar";
                $allowed = ["class"];
            } elseif ($toc and mwClassOk($cls)) {
                $options[] = ":class: " + $cls;
                $allowed = ["class"];
            }
            $body = mwBlocks($n.children, $ctx, $at, $width);
        }
        when "rubric" {
            def pr as MwPlain init mwPlain($n);
            if (not $pr.ok or not mwArgOk($pr.text)) {
                mwLose($ctx, $at, "a rubric directive holds one line of plain text");
                return "";
            }
            $name = "rubric";
            $arg = $pr.text;
            $allowed = ["class"];
        }
        when "container" {
            $name = "container";
            if (maps.has($n.attrs, "class")) {
                $arg = $n.attrs["class"];
                if (not mwClassOk($arg)) {
                    mwLose($ctx, $at + "/attrs/class", "a container's class reads back changed");
                    return "";
                }
            }
            $body = mwBlocks($n.children, $ctx, $at, $width);
            $allowed = ["class"];
        }
        when "quote" {
            $name = doctree.attr($n, "class");
            if (not lists.contains(["epigraph", "highlights", "pull-quote"], $name)) {
                mwLose(
                    $ctx,
                    $at + "/attrs/class",
                    "myst writes a quote of class epigraph, highlights or pull-quote only");
                return "";
            }
            $body = mwBlocks($n.children, $ctx, $at, $width);
            $allowed = ["class"];
        }
        when "toc" {
            $name = "contents";
            $arg = $n.title;
            if ($arg != "" and not mwArgOk($arg)) {
                mwLose($ctx, $at + "/title", "a contents directive needs a one-line title");
                return "";
            }
            if (maps.has($n.attrs, "depth")) {
                $options[] = ":depth: " + $n.attrs["depth"];
            }
            $allowed = ["depth"];
        }
        when "figure" { return mwFigure($n, $ctx, $at, $width); }
    }
    for (def k in lists.sort(maps.keys($n.attrs))) {
        if (not lists.contains($allowed, $k)) {
            mwLose($ctx, $at + "/attrs/" + $k, "this directive cannot carry the attribute");
            return "";
        }
        if ($k == "class" and $n.kind != "container" and $n.kind != "quote" and
            $n.kind != "topic") {
            if (not mwClassOk($n.attrs[$k])) {
                mwLose($ctx, $at + "/attrs/class", "a directive's class reads back changed");
                return "";
            }
            $options[] = ":class: " + $n.attrs[$k];
        }
    }
    return mwDirectiveText($name, $arg, $options, $body);
}

# mwListDepth is how deep the lists of a topic holding one list nest, 0 when it
# holds anything else.
func mwListDepth(n as doctree.Node) as int {
    if ($n.kind == "topic" and (len($n.children) != 1 or $n.children[0].kind != "list")) {
        return 0;
    }
    def most as int init 0;
    for (def c in $n.children) {
        $most = math.max($most, mwListDepth($c));
    }
    if ($n.kind == "list") {
        return $most + 1;
    }
    return $most;
}

# The admonition directives whose name is their kind, as myst.j lists them.
def const MW_DIRECTIVE_ADMONITIONS as list of string init [
    "attention",
    "caution",
    "danger",
    "error",
    "hint",
    "important",
    "note",
    "tip",
    "warning"
];

# mwDirectiveText assembles a directive in a backtick fence longer than any
# fence of its content.
func mwDirectiveText(
    name as string,
    arg as string,
    options as list of string,
    body as string) as string {
    def head as string init '{' + $name + '}';
    if ($arg != "") {
        $head = $head + " " + $arg;
    }
    def inner as list of string init [];
    for (def o in $options) {
        $inner[] = $o;
    }
    if ($body != "") {
        if (len($inner) > 0) {
            $inner[] = "";
        }
        $inner[] = $body;
    }
    def text as string init strings.join($inner, "\n");
    return mwFenced(mwFenceFor($text, "`"), $head, $text);
}

func mwFigure(n as doctree.Node, ctx as MwCtx, at as string, width as int) as string {
    if (len($n.children) == 0) {
        mwLose($ctx, $at, "a figure directive opens with its image");
        return "";
    }
    def img as doctree.Node init $n.children[0];
    def imgAt as string init $at + "/children/0";
    def options as list of string init [];
    if ($img.kind == "link" and len($img.children) == 1 and $img.title == "" and
        len($img.attrs) == 0 and mwArgOk($img.url)) {
        $options[] = ":target: " + $img.url;
        $img = $img.children[0];
        $imgAt = $imgAt + "/children/0";
    }
    if ($img.kind != "image") {
        mwLose($ctx, $at, "a figure directive opens with its image");
        return "";
    }
    if (not mwArgOk($img.url) or regex.matches('\s', $img.url) or $img.title != "") {
        mwLose($ctx, $imgAt, "a figure's image needs a URL without spaces and no title");
        return "";
    }
    if ($img.text != $img.url) {
        if (not mwArgOk($img.text)) {
            mwLose($ctx, $imgAt + "/text", "a figure's alt text is one trimmed line");
            return "";
        }
        $options[] = ":alt: " + $img.text;
    }
    for (def k in lists.sort(maps.keys($img.attrs))) {
        if (($k != "width" and $k != "height") or not mwArgOk($img.attrs[$k])) {
            mwLose($ctx, $imgAt + "/attrs/" + $k, "a figure's image carries width and height only");
            return "";
        }
        $options[] = ":" + $k + ": " + $img.attrs[$k];
    }
    for (def k in lists.sort(maps.keys($n.attrs))) {
        if ($k == "class" and mwClassOk($n.attrs[$k])) {
            $options[] = ":figclass: " + $n.attrs[$k];
        } elseif ($k == "width" and mwArgOk($n.attrs[$k])) {
            $options[] = ":figwidth: " + $n.attrs[$k];
        } else {
            mwLose($ctx, $at + "/attrs/" + $k, "a figure directive cannot carry the attribute");
            return "";
        }
    }
    def parts as list of string init [];
    def k as int init 1;
    for (def c in $n.children[1..]) {
        def here as string init $at + "/children/{$k}";
        if ($c.kind == "caption" and $k == 1) {
            $parts[] = mwRun($c.children, $ctx, $here, $width);
        } elseif ($c.kind == "legend" and $k == len($n.children) - 1) {
            if ($k == 1) {
                mwLose($ctx, $here, "a figure's legend follows its caption");
                return "";
            }
            $parts[] = mwBlocks($c.children, $ctx, $here, $width);
        } else {
            mwLose($ctx, $here, "a figure directive holds an image, a caption and a legend");
            return "";
        }
        $k = $k + 1;
    }
    return mwDirectiveText("figure", $img.url, $options, strings.join($parts, "\n\n"));
}

# --- metadata -------------------------------------------------------------

# mwYamlString writes a YAML double-quoted scalar.
func mwYamlString(s as string) as string {
    def out as list of string init ["\""];
    def hex as string init "0123456789abcdef";
    for (def c in strings.chars($s)) {
        def cp as int init convert.toCodepoint($c);
        if ($c == "\\" or $c == "\"") {
            $out[] = "\\" + $c;
        } elseif ($cp < 0x20 or $cp == 0x7f or ($cp >= 0x80 and $cp <= 0x9f) or $cp == 0x2028 or
            $cp == 0x2029 or $cp == 0xfeff) {
            $out[] = "\\u" + $hex[($cp >> 12) & 15..(($cp >> 12) & 15) + 1] +
                $hex[($cp >> 8) & 15..(($cp >> 8) & 15) + 1] +
                $hex[($cp >> 4) & 15..(($cp >> 4) & 15) + 1] +
                $hex[$cp & 15..($cp & 15) + 1];
        } else {
            $out[] = $c;
        }
    }
    $out[] = "\"";
    return strings.join($out, "");
}

func mwYamlList(xs as list of string) as string {
    def parts as list of string init [];
    for (def x in $xs) {
        $parts[] = mwYamlString($x);
    }
    return "[" + strings.join($parts, ", ") + "]";
}

# mwFrontMatter writes a document's metadata as YAML front matter.
func mwFrontMatter(m as doctree.Meta, ctx as MwCtx) as string {
    def lines as list of string init ["---"];
    if ($m.title != "") {
        $lines[] = "title: " + mwYamlString($m.title);
    }
    if ($m.subtitle != "") {
        $lines[] = "subtitle: " + mwYamlString($m.subtitle);
    }
    if (len($m.authors) > 0) {
        $lines[] = "authors: " + mwYamlList($m.authors);
    }
    if ($m.date != "") {
        $lines[] = "date: " + mwYamlString($m.date);
    }
    if ($m.lang != "") {
        $lines[] = "lang: " + mwYamlString($m.lang);
    }
    if (len($m.keywords) > 0) {
        $lines[] = "keywords: " + mwYamlList($m.keywords);
    }
    for (def k in lists.sort(maps.keys($m.extra))) {
        if (lists.contains(MW_META_KEYS, $k)) {
            mwLose(
                $ctx,
                "/root/meta/extra/" + $k,
                "front matter gives this key a meaning of its own");
            continue;
        }
        $lines[] = mwYamlString($k) + ": " + mwYamlString($m.extra[$k]);
    }
    $lines[] = "---";
    return strings.join($lines, "\n");
}

# --- the write -------------------------------------------------------------

# mwHas reports whether a node of one of `kinds` sits in the tree.
func mwHas(n as doctree.Node, kinds as list of string) as bool {
    if (lists.contains($kinds, $n.kind)) {
        return true;
    }
    for (def c in $n.children) {
        if (mwHas($c, $kinds)) {
            return true;
        }
    }
    return false;
}

# mwHasExtension reports whether an extension node sits in the tree.
func mwHasExtension(n as doctree.Node) as bool {
    if (doctree.extensionName($n) != "") {
        return true;
    }
    for (def c in $n.children) {
        if (mwHasExtension($c)) {
            return true;
        }
    }
    return false;
}

func mwCheckOptions(o as MwOpts, where as string) {
    if ($o.width < 0) {
        mwFail($where, "width must not be negative, got {$o.width}");
    }
    if (not lists.contains(["-", "*", "+"], $o.bullet)) {
        mwFail($where, "bullet must be -, * or +, got \"" + $o.bullet + "\"");
    }
    if (not lists.contains(["*", "_"], $o.emphasis)) {
        mwFail($where, "emphasis must be * or _, got \"" + $o.emphasis + "\"");
    }
    if (not lists.contains(["**", "__"], $o.strong)) {
        mwFail($where, "strong must be ** or __, got \"" + $o.strong + "\"");
    }
    if (not lists.contains(["atx", "setext"], $o.headingStyle)) {
        mwFail($where, "headingStyle must be atx or setext, got \"" + $o.headingStyle + "\"");
    }
}

# mwEased is the tree, under "drop", with what Markdown has no form for but
# whose text it can write rewritten: a line break in a cell or an `atx` heading
# becomes a space; the paragraphs of a cell become its inline
# content, a space between two; a definition's lone paragraph becomes its
# content; a term without a definition gets an empty one, a definition without a
# term goes; the inline content of a
# list that has paragraphs, or inline content
# after a block, becomes paragraphs; and an empty HTML comment parts two
# definition lists in a row.
func mwEased(n as doctree.Node, atx as bool) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        def k as doctree.Node init $c;
        if (len($c.children) > 0) {
            $k = mwEased($c, $atx);
        }
        if ($k.kind == "definition_list") {
            $k.children = mwPaired($k.children);
            if (len($k.children) == 0) {
                continue;
            }
        }
        if ($k.kind == "definition_list" and len($kids) > 0 and
            $kids[len($kids) - 1].kind == "definition_list") {
            def part as doctree.Node init wdNode("html_block", "<!-- -->");
            $kids[] = $part;
        }
        $kids[] = $k;
    }
    if ($n.kind == "cell") {
        $kids = wdSpaced(mwJoined($kids));
    } elseif ($n.kind == "heading" and $atx) {
        $kids = wdSpaced($kids);
    } elseif ($n.kind == "def_desc" and len($kids) == 1 and $kids[0].kind == "paragraph" and
        len($kids[0].attrs) == 0) {
        $kids = $kids[0].children;
    } elseif ($n.kind == "list" and mwIsMixed($kids)) {
        for (def k in 0..len($kids)) {
            $kids[$k].children = wdParagraphs($kids[$k].children, mwIsInline);
        }
    }
    $n.children = $kids;
    return $n;
}

# mwPaired is a definition list's children with an empty definition after each
# term that has none, and without the definitions before the first term.
func mwPaired(kids as list of doctree.Node) as list of doctree.Node {
    def out as list of doctree.Node init [];
    def open as bool init false;
    for (def c in $kids) {
        if ($c.kind == "def_desc" and len($out) == 0) {
            continue;
        }
        if ($open and $c.kind == "def_term") {
            $out[] = wdNode("def_desc", "");
        }
        $open = $c.kind == "def_term";
        $out[] = $c;
    }
    if ($open) {
        $out[] = wdNode("def_desc", "");
    }
    return $out;
}

# mwJoined is a cell's content with each paragraph replaced by its own, and a
# space where a paragraph or another block parted two pieces of text.
func mwJoined(kids as list of doctree.Node) as list of doctree.Node {
    def out as list of doctree.Node init [];
    def parted as bool init false;
    for (def c in $kids) {
        if (mwIsInline($c)) {
            if ($parted and len($out) > 0) {
                $out[] = wdNode("text", " ");
            }
            $parted = false;
            $out[] = $c;
            continue;
        }
        if ($c.kind != "paragraph") {
            $parted = true;
            $out[] = $c;
            continue;
        }
        if (len($out) > 0 and len($c.children) > 0) {
            $out[] = wdNode("text", " ");
        }
        for (def x in $c.children) {
            $out[] = $x;
        }
        $parted = true;
    }
    return $out;
}

# mwIsMixed reports whether the inline content of a list's items cannot stay
# bare: an item holds a paragraph, or inline content after a block.
func mwIsMixed(items as list of doctree.Node) as bool {
    for (def item in $items) {
        def block as bool init false;
        for (def c in $item.children) {
            if ($c.kind == "paragraph" or ($block and mwIsInline($c))) {
                return true;
            }
            $block = $block or not mwIsInline($c);
        }
    }
    return false;
}

# mwPlaced is the tree with its footnotes where the reader puts them: the ones
# that are referenced, numbered by their first reference, at the end of the
# document (or of the MyST directive that holds them, whose content is read on
# its own). A reference to no footnote goes.
func mwPlaced(n as doctree.Node, myst as bool) as doctree.Node {
    def ns as WdNotes;
    $ns = mwNotesOf($n, $myst, $ns);
    def nt as MwNumbers;
    def got as MwNumbered init mwNumber($n, $myst, $ns, $nt);
    def out as doctree.Node init $got.node;
    $nt = $got.nt;
    # A note's own references count after those before it: `$nt.order` grows.
    def k as int init 0;
    while ($k < len($nt.order)) {
        $got = mwNumber($ns.all[$nt.order[$k]], $myst, $ns, $nt);
        $nt = $got.nt;
        def note as doctree.Node init $got.node;
        $note.attrs = {"label": "{$k + 1}", "id": "fn-{$k + 1}"};
        $out.children[] = $note;
        $k = $k + 1;
    }
    return $out;
}

# The number each footnote got: the notes' indexes in the order of their first
# reference, and the number by index.
def struct MwNumbers {
    order as list of int,
    num as map of int to int
};

def struct MwNumbered {
    node as doctree.Node,
    nt as MwNumbers
};

# mwOwnNotes reports whether a block's content is read on its own, with
# footnotes of its own: that of a MyST directive.
func mwOwnNotes(n as doctree.Node, myst as bool) as bool {
    if (not $myst) {
        return false;
    }
    match ($n.kind) {
        when "topic", "container", "figure" { return true; }
        when "quote" { return maps.has($n.attrs, "class"); }
        when "table" { return $n.title != ""; }
        when "admonition" {
            return not lists.contains(MW_ALERTS, $n.lang) or len($n.attrs) > 0 or
                mwHas($n, ["footnote"]);
        }
    }
    return false;
}

# mwNotesOf adds the footnotes under `n` to `ns`, but for those a directive
# keeps. Call it as `$ns = mwNotesOf($n, $myst, $ns);`.
func mwNotesOf(n as doctree.Node, myst as bool, ns as WdNotes) as WdNotes { # lint-disable: L205
    for (def c in $n.children) {
        if ($c.kind == "footnote") {
            $ns = wdAddNote($ns, $c);
        }
        if (len($c.children) > 0 and not mwOwnNotes($c, $myst)) {
            $ns = mwNotesOf($c, $myst, $ns);
        }
    }
    return $ns;
}

# mwNumber is `n` without the footnotes in it, its references numbered.
func mwNumber(n as doctree.Node, myst as bool, ns as WdNotes, nt as MwNumbers) as MwNumbered {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "footnote") {
            continue;
        }
        if ($c.kind == "footnote_ref") {
            def at as int init wdNoteOf($ns, $c);
            if ($at < 0) {
                continue;
            }
            if (not maps.has($nt.num, $at)) {
                $nt.order[] = $at;
                $nt.num[$at] = len($nt.order);
            }
            $c.text = "{$nt.num[$at]}";
            $c.url = "#fn-" + $c.text;
            $c.attrs = {};
            $kids[] = $c;
        } elseif (len($c.children) == 0) {
            $kids[] = $c;
        } elseif (mwOwnNotes($c, $myst)) {
            $kids[] = mwPlaced($c, $myst);
        } else {
            def got as MwNumbered init mwNumber($c, $myst, $ns, $nt);
            $nt = $got.nt;
            $kids[] = $got.node;
        }
    }
    $n.children = $kids;
    return MwNumbered{node: $n, nt: $nt};
}

# mwWrite is the whole write: fit the tree to `caps`, write it, read it back.
# Under "drop" the losses the writing finds take their parts out of the tree and
# the write starts again, so the output is read back under either `onLoss` and
# never holds a shape the tree does not. Where it reads back differently all the
# same, the member that differs goes, WD_RETRIES times at most.
func mwWrite(
    tree as doctree.Node,
    caps as doctree.Caps,
    o as MwOpts,
    myst as bool,
    where as string) as string {
    mwCheckOptions($o, $where);
    def c as doctree.Caps init $caps;
    if ($o.hook != null) {
        $c.extensions = "whole";
    }
    def t as doctree.Node init doctree.fitTo($tree, $c, $o.onLoss, $where);
    def drop as bool init $o.onLoss == "drop";
    # What a hook writes for an extension node may hold notes of its own.
    def notes as bool init $t.kind == "document" and wdHasNotes($t) and
        not ($o.hook != null and mwHasExtension($t));
    def retries as int init 0;
    while (true) {
        if ($drop) {
            $t = mwEased($t, $o.headingStyle != "setext");
        }
        if ($notes) {
            def placed as doctree.Node init mwPlaced($t, $myst);
            if ($drop) {
                $t = $placed;
            } else {
                mwCheckNotes($t, $placed, $where);
            }
        }
        if ($drop) {
            $t = doctree.normalize($t);
        }
        def ctx as MwCtx init mwContext($t, $o, $myst, $where);
        def ats as list of string init [];
        def why as string init "";
        def out as MwOut;
        try {
            $out = mwWriteFitted($t, $ctx);
        } catch (e) {
            if ($e.kind != MW_LOSS) {
                throw $e;
            }
            def l as MwLoss init $e;
            $ats[] = $l.at;
            $why = $l.message;
        }
        while (channel.size($ctx.lost) > 0) {
            def l as MwLoss init channel.recv($ctx.lost);
            $ats[] = $l.at;
            $why = $l.message;
        }
        def next as WdDropped;
        if (len($ats) > 0) {
            $next = wdDropAll($t, $ats);
        } elseif ($out.differs == "") {
            return $out.text;
        } else {
            $why = $where + ": " + $out.differs + ": does not read back as written (onLoss \"" +
                $o.onLoss + "\")";
            $retries = $retries + 1;
            if (not $drop or $retries > WD_RETRIES) {
                throw Error{kind: "doctree", message: $why};
            }
            $next = wdDropDifference($t, wdOwn($t, $out.differs));
        }
        if ($next.empty) {
            return "";
        }
        if ($next.tree == $t) {
            mwFail($why, "nothing to leave out");
        }
        $t = $next.tree;
    }
    return "";
}

# mwCheckNotes refuses footnotes that are not where, or not numbered as, the
# reader has them.
func mwCheckNotes(t as doctree.Node, placed as doctree.Node, where as string) {
    def d as string init doctree.difference(wdUnlinked($t), doctree.normalize(wdUnlinked($placed)));
    if ($d != "") {
        mwFail(
            $where,
            $d + ": footnotes are numbered by their first reference and stand at the end, " +
                "each with a reference (onLoss \"refuse\")");
    }
}

func mwContext(t as doctree.Node, o as MwOpts, myst as bool, where as string) as MwCtx {
    def ctx as MwCtx;
    $ctx.myst = $myst;
    $ctx.math = mwHas($t, ["math", "math_inline"]);
    $ctx.refuse = $o.onLoss != "drop";
    $ctx.where = $where;
    $ctx.o = $o;
    $ctx.lost = channel.make(WD_LOSS_BATCH);
    return $ctx;
}

# A written tree: its text, and where that reads back differently ("" when it
# reads back as the tree, or when there are losses to take out first).
def struct MwOut {
    text as string,
    differs as string
};

# mwWriteFitted writes a fitted tree and reads the output back.
func mwWriteFitted(t as doctree.Node, ctx as MwCtx) as MwOut {
    def blocks as list of doctree.Node init [$t];
    if ($t.kind == "document") {
        $blocks = $t.children;
    }
    def parts as list of string init [];
    def none as doctree.Meta;
    def meta as bool init $t.kind == "document" and $t.meta != $none;
    if ($meta) {
        $parts[] = mwFrontMatter($t.meta, $ctx);
    }
    def body as string init "";
    if ($t.kind == "document") {
        $body = mwBlocks($blocks, $ctx, "/root", $ctx.o.width);
    } else {
        $body = mwBlock($t, $ctx, "/root", $ctx.o.width, false);
    }
    if (channel.size($ctx.lost) > 0) {
        return MwOut{text: "", differs: ""};
    }
    if ($body != "") {
        $parts[] = $body;
    }
    def out as string init strings.join($parts, "\n\n");
    if ($out != "") {
        $out = $out + "\n";
    }
    if (strings.startsWith($out, "\uFEFF")) {
        # At the start of a document it would be a byte order mark.
        $out = mwEntity("\uFEFF") + $out[1..];
    }
    if ($ctx.o.hook != null and mwHasExtension($t)) {
        return MwOut{text: $out, differs: ""};
    }
    def back as doctree.Node init mwReread($out, $ctx.math, $meta);
    return MwOut{text: $out, differs: wdDiffers($t, $back)};
}
