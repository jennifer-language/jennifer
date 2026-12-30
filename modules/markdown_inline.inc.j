# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.27.0
#
# The line loop and the inline scan are single long functions by design.
# lint-disable-file: L201
#
# markdown_inline.inc.j - the inline phase of the markdown parser. Included
# (textual splice) into markdown.j; it declares no `use` of its own and relies
# on the includer's imports and helpers. Private to the markdown module.
#
# CommonMark's inline algorithm. One left-to-right scan turns the text into
# tokens: runs of text, finished nodes (code spans, autolinks, breaks), and
# delimiter runs (`*`, `_`, `~`, `=`, `^`) and brackets that may still become
# markup. A `]` that completes a link wraps the tokens since its `[`, and
# `processEmphasis` pairs delimiter runs with CommonMark's rules (flanking, the
# rule of three). Pairings are recorded on the tokens as tags to open and
# close; `buildInline` then nests the nodes in one pass. Nothing is rebuilt per
# match, so the work stays linear in the text.
#
# Extensions beside CommonMark's `*` / `_`: `~~strike~~` and `~sub~`, `==mark==`
# and `^sup^` use the same delimiter machinery (a subscript or superscript may
# not contain whitespace), and a `{...}` attribute list right after a link or
# image sets its attributes. Raw inline HTML becomes an `html_inline` node
# (markup inside a tag is not parsed); the renderer escapes it unless raw HTML
# is allowed.

# One inline token. `kind` is "text", "node" (a finished node, `node` its index
# in IS.nodes), "delim" (a delimiter run of `ch`, `len0` long, `remain` of it
# unused), "open" (a bracket that became a link / image: `node` is its
# template's index) or "close". `opens` holds the length of each delimiter
# pair a run opens, innermost first, and `closes` how many it closes.
def struct Tok {
    kind as string,
    text as string,
    node as int,
    ch as string,
    len0 as int,
    remain as int,
    canOpen as bool,
    canClose as bool,
    opens as list of int,
    closes as int
};

# An open `[` or `![` on the bracket stack: its token, whether it may still
# open a link, how deep the delimiter stack was then, and where its text
# starts.
def struct Bracket {
    tok as int,
    image as bool,
    active as bool,
    dsLen as int,
    pos as int
};

# The inline scanner's state. `cs` is the text's character list; it lives here
# so `flush` reads it from the scanner it updates in place rather than taking
# it as a parameter, which is copied on every call wherever read-only
# parameters are not borrowed (a module called from a re-entering task).
# `pend` is text read since the last token, which `flush` joins into one.
def struct IS {
    cs as list of string,
    pend as list of string,
    toks as list of Tok,
    nodes as list of doctree.Node,
    ds as list of int,
    nxt as list of int,
    prv as list of int,
    at as int,
    brackets as list of Bracket,
    nbr as int,
    line as int
};

def struct LabelScan {
    ok as bool,
    label as string,
    end as int
};

def struct DestScan {
    ok as bool,
    url as string,
    end as int
};

def struct TitleScan {
    ok as bool,
    title as string,
    end as int
};

# A paragraph's inline nodes, and what they cost of the node budget: the nodes
# and the text its reference links copied.
def struct Inlines {
    nodes as list of doctree.Node,
    cost as int
};

# What the scan for raw HTML has learned of a text: the attribute positions a
# tag cannot be completed from, and the terminators that do not come again. It
# keeps a text of many `<` linear.
def struct TagScan {
    dead as map of int to bool,
    gone as map of string to bool,
    end as int
};

# An inline link's `(destination "title")` after its label.
def struct LinkTail {
    ok as bool,
    url as string,
    title as string,
    end as int
};

def const ASCII_PUNCT as string init '!"#$%&' + "'" + '()*+,-./:;<=>?@[\]^_`{|}~';
# Inline nesting deeper than this is a kind "limit" error, a cap far past any
# real document.
def const INLINE_MAX_DEPTH as int init 32;
# The most tokens one paragraph may hold, checked as it is scanned.
def const MAX_INLINE_TOKENS as int init 100000;
# A reference link copies its definition's URL and title: one node of the
# budget for each this many characters.
def const REF_COPY_CHARS as int init 64;
# The longest link or footnote label (CommonMark).
def const MAX_LABEL as int init 999;
def const URI_AUTOLINK_RE as string init '^<([A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*)>$';
def const EMAIL_AUTOLINK_RE as string init "^<([a-zA-Z0-9.!#$%&'*+/=?^_`\{|\}~-]+@[a-zA-Z0-9]" +
    '(?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*)>$';
def const INLINE_TAG_RE as string init '^(?:<[A-Za-z][A-Za-z0-9-]*' +
    '(?:\s+[A-Za-z_:][A-Za-z0-9_.:-]*' +
    '(?:\s*=\s*(?:[^\s"' + "'" + '=<>`]+|' + "'[^']*'" +
    '|"[^"]*"))?)*\s*/?>|</[A-Za-z][A-Za-z0-9-]*\s*>' +
    '|<![A-Za-z][^>]*>)$';

func isAsciiPunct(c as string) {
    return len($c) == 1 and strings.contains(ASCII_PUNCT, $c);
}

func isSpaceChar(c as string) {
    return $c == " " or $c == "\t" or $c == "\n" or $c == "\r" or $c == " " or
        $c == "\u000C" or regex.matches('^\pZ$', $c);
}

func isPunctChar(c as string) {
    return isAsciiPunct($c) or regex.matches('^[\pP\pS]$', $c);
}

# unescapeText applies backslash escapes and entity references to text that
# is not inline-parsed further: a link destination or title, a code fence's
# info string.
func unescapeText(s as string) {
    return decodeText($s, strings.contains($s, "\\"));
}

# scanLabel reads a link label `[...]` at j: no unescaped brackets inside, at
# most 999 characters.
func scanLabel(cs as list of string, j as int) {
    def bad as LabelScan init LabelScan{ok: false, label: "", end: $j};
    def n as int init len($cs);
    def k as int init $j + 1;
    while ($k < $n and $cs[$k] != "]") {
        if ($cs[$k] == "[") {
            return $bad;
        }
        if ($cs[$k] == "\\" and $k + 1 < $n) {
            $k = $k + 1;
        }
        $k = $k + 1;
        if ($k - $j > 1000) {
            return $bad;
        }
    }
    if ($k >= $n) {
        return $bad;
    }
    return LabelScan{ok: true, label: strings.join($cs[$j + 1..$k], ""), end: $k + 1};
}

# scanDest reads a link destination at j: `<...>` or a run without spaces
# whose parentheses balance. `allowEmpty` admits a bare `<>`.
func scanDest(cs as list of string, j as int, allowEmpty as bool) {
    def bad as DestScan init DestScan{ok: false, url: "", end: $j};
    def n as int init len($cs);
    if ($j < $n and $cs[$j] == "<") {
        def k as int init $j + 1;
        while ($k < $n and $cs[$k] != ">") {
            if ($cs[$k] == "\n" or $cs[$k] == "<") {
                return $bad;
            }
            if ($cs[$k] == "\\" and $k + 1 < $n) {
                $k = $k + 1;
            }
            $k = $k + 1;
        }
        if ($k >= $n) {
            return $bad;
        }
        return DestScan{
            ok: true,
            url: unescapeText(strings.join($cs[$j + 1..$k], "")),
            end: $k + 1
        };
    }
    def k as int init $j;
    def depth as int init 0;
    while ($k < $n) {
        def c as string init $cs[$k];
        if ($c == "\\" and $k + 1 < $n and isAsciiPunct($cs[$k + 1])) {
            $k = $k + 2;
            continue;
        }
        if ($c == " " or $c == "\t" or $c == "\n" or $c < " ") {
            break;
        }
        if ($c == "(") {
            $depth = $depth + 1;
            if ($depth > 32) {
                return $bad;
            }
        } elseif ($c == ")") {
            if ($depth == 0) {
                break;
            }
            $depth = $depth - 1;
        }
        $k = $k + 1;
    }
    if ($k == $j or $depth != 0) {
        return $bad;
    }
    return DestScan{ok: true, url: unescapeText(strings.join($cs[$j..$k], "")), end: $k};
}

# scanTitle reads a link title at j: `"..."`, `'...'` or `(...)`.
func scanTitle(cs as list of string, j as int) {
    def bad as TitleScan init TitleScan{ok: false, title: "", end: $j};
    def n as int init len($cs);
    if ($j >= $n) {
        return $bad;
    }
    def open as string init $cs[$j];
    def close as string init $open;
    if ($open == "(") {
        $close = ")";
    } elseif ($open != "\"" and $open != "'") {
        return $bad;
    }
    def k as int init $j + 1;
    while ($k < $n and $cs[$k] != $close) {
        if ($open == "(" and $cs[$k] == "(") {
            return $bad;
        }
        if ($cs[$k] == "\n" and $k + 1 < $n and $cs[$k + 1] == "\n") {
            return $bad;
        }
        if ($cs[$k] == "\\" and $k + 1 < $n) {
            $k = $k + 1;
        }
        $k = $k + 1;
    }
    if ($k >= $n) {
        return $bad;
    }
    return TitleScan{ok: true, title: unescapeText(strings.join($cs[$j + 1..$k], "")), end: $k + 1};
}

func skipWs(cs as list of string, p as int) {
    def j as int init $p;
    while ($j < len($cs) and ($cs[$j] == " " or $cs[$j] == "\t" or $cs[$j] == "\n")) {
        $j = $j + 1;
    }
    return $j;
}

# linkTail reads `(destination "title")` where cs[p] is the `(`.
func linkTail(cs as list of string, p as int) {
    def bad as LinkTail init LinkTail{ok: false, url: "", title: "", end: $p};
    def n as int init len($cs);
    def j as int init skipWs($cs, $p + 1);
    if ($j < $n and $cs[$j] == ")") {
        return LinkTail{ok: true, url: "", title: "", end: $j + 1};
    }
    def d as DestScan init scanDest($cs, $j, true);
    if (not $d.ok) {
        return $bad;
    }
    def k as int init skipWs($cs, $d.end);
    def title as string init "";
    if ($k > $d.end and $k < $n and ($cs[$k] == "\"" or $cs[$k] == "'" or $cs[$k] == "(")) {
        def t as TitleScan init scanTitle($cs, $k);
        if (not $t.ok) {
            return $bad;
        }
        $title = $t.title;
        $k = skipWs($cs, $t.end);
    }
    if ($k >= $n or $cs[$k] != ")") {
        return $bad;
    }
    return LinkTail{ok: true, url: $d.url, title: $title, end: $k + 1};
}

# --- tokens -------------------------------------------------------------

func textTok(s as string) {
    def t as Tok;
    $t.kind = "text";
    $t.text = $s;
    return $t;
}

# putNode adds a finished node as a token.
func putNode(sc as IS, n as doctree.Node) { # lint-disable: L205
    def t as Tok;
    $t.kind = "node";
    $t.node = len($sc.nodes);
    $sc.nodes[] = $n;
    $sc.toks[] = $t;
    return $sc;
}

# hold adds the text cs[from..to] to the pending text.
func hold(sc as IS, from as int, upto as int) { # lint-disable: L205
    if ($upto > $from) {
        $sc.pend[] = strings.join($sc.cs[$from..$upto], "");
    }
    return $sc;
}

# flush moves the pending text and cs[from..to] into one text token.
func flush(sc as IS, from as int, upto as int) { # lint-disable: L205
    $sc = hold($sc, $from, $upto);
    if (len($sc.pend) > 0) {
        $sc.toks[] = textTok(strings.join($sc.pend, ""));
        $sc.pend = [];
    }
    return $sc;
}

# delimTok builds the token for a delimiter run, with CommonMark's flanking
# rules deciding whether it can open and close.
func delimTok(ch as string, len0 as int, before as string, after as string) {
    def t as Tok;
    $t.kind = "delim";
    $t.ch = $ch;
    $t.len0 = $len0;
    $t.remain = $len0;
    def bs as bool init isSpaceChar($before);
    def as2 as bool init isSpaceChar($after);
    def bp as bool init isPunctChar($before);
    def ap as bool init isPunctChar($after);
    def left as bool init not $as2 and (not $ap or $bs or $bp);
    def right as bool init not $bs and (not $bp or $as2 or $ap);
    if ($ch == "_") {
        $t.canOpen = $left and (not $right or $bp);
        $t.canClose = $right and (not $left or $ap);
    } else {
        $t.canOpen = $left;
        $t.canClose = $right;
    }
    return $t;
}

# isDelimRun is true for the delimiter runs this parser pairs: `*` and `_` of
# any length, `~` of one or two, `==` and a single `^`.
func isDelimRun(ch as string, n as int) {
    match ($ch) {
        when "*", "_" { return true; }
        when "~" { return $n <= 2; }
        when "=" { return $n == 2; }
        when "^" { return $n == 1; }
        else { return false; }
    }
}

# --- emphasis -----------------------------------------------------------

# compatible applies CommonMark's rule of three (for `*` / `_`) and the
# same-length rule (for `~`) to an opener / closer pair.
func compatible(o as Tok, c as Tok) {
    if ($o.ch == "~") {
        return $o.len0 == $c.len0;
    }
    if ($o.ch != "*" and $o.ch != "_") {
        return true;
    }
    if (($o.canClose or $c.canOpen) and ($o.len0 + $c.len0) % 3 == 0 and
        not ($o.len0 % 3 == 0 and $c.len0 % 3 == 0)) {
        return false;
    }
    return true;
}

# spanHasSpace is true when the tokens strictly between two token indices hold
# whitespace or anything but text (a subscript / superscript holds plain,
# space-free text).
func spanHasSpace(toks as list of Tok, from as int, upto as int) {
    for (def k in $from + 1..$upto) {
        if ($toks[$k].kind != "text" or regex.matches('\s', $toks[$k].text)) {
            return true;
        }
    }
    return false;
}

func emphasisNode(ch as string, count as int) {
    match ($ch) {
        when "~" { if ($count == 2) {
            return nodeOf("strikethrough");
        }
        return nodeOf("subscript"); }
        when "=" { return nodeOf("highlight"); }
        when "^" { return nodeOf("superscript"); }
        else { if ($count == 2) {
            return nodeOf("strong");
        }
        return nodeOf("emphasis"); }
    }
}

# The delimiter stack keeps its retired entries in place and skips them with
# two find links per entry, like a union-find: `nxt[k]` is k while entry k is
# alive, else a lower bound of the next alive entry above it (len(ds) when
# there is none yet); `prv[k]` likewise points down (-1 below the first).
# Following a link halves the path behind it, so no retired entry is walked
# more than a few times and processEmphasis stays near-linear (rewalking and
# reclearing retired entries would be quadratic in nested runs).

# nextAliveIn is the first alive delimiter at or after k (len(ds) if none),
# left in `$sc.at`; it shortens the links it follows, so call it as
# `$sc = nextAliveIn($sc, k);`.
func nextAliveIn(sc as IS, k as int) { # lint-disable: L205
    def n as int init len($sc.ds);
    def r as int init $k;
    while ($r < $n and $sc.nxt[$r] != $r) {
        def up as int init $sc.nxt[$r];
        if ($up < $n) {
            $sc.nxt[$r] = $sc.nxt[$up];
            $r = $sc.nxt[$r];
        } else {
            $r = $up;
        }
    }
    $sc.at = $r;
    return $sc;
}

# prevAliveIn is the last alive delimiter at or before k (-1 if none), left in
# `$sc.at`; call it as `$sc = prevAliveIn($sc, k);`.
func prevAliveIn(sc as IS, k as int) { # lint-disable: L205
    def r as int init $k;
    while ($r >= 0 and $sc.prv[$r] != $r) {
        def down as int init $sc.prv[$r];
        if ($down >= 0) {
            $sc.prv[$r] = $sc.prv[$down];
            $r = $sc.prv[$r];
        } else {
            $r = $down;
        }
    }
    $sc.at = $r;
    return $sc;
}

# retire takes delimiter k off the stack; call it as `$sc = retire($sc, k);`.
func retire(sc as IS, k as int) { # lint-disable: L205
    $sc.nxt[$k] = $k + 1;
    $sc.prv[$k] = $k - 1;
    return $sc;
}

# retireFrom takes every alive delimiter from k up off the stack, visiting
# only the alive ones.
func retireFrom(sc as IS, k as int) { # lint-disable: L205
    $sc = nextAliveIn($sc, $k);
    while ($sc.at < len($sc.ds)) {
        def m as int init $sc.at;
        $sc = retire($sc, $m);
        $sc = nextAliveIn($sc, $m + 1);
    }
    return $sc;
}

# processEmphasis pairs the delimiter runs above `bottom` on the delimiter
# stack (CommonMark's process_emphasis), recording each pair as an open tag on
# the opener and a close on the closer, then retires them all. Only alive
# entries are visited (see nextAliveIn), so a run of nested pairs costs time
# linear in its length.
func processEmphasis(sc as IS, bottom as int) { # lint-disable: L205
    def floors as map of string to int init {};
    $sc = nextAliveIn($sc, $bottom);
    def cur as int init $sc.at;
    while ($cur < len($sc.ds)) {
        def ct as int init $sc.ds[$cur];
        if (not $sc.toks[$ct].canClose) {
            $sc = nextAliveIn($sc, $cur + 1);
            $cur = $sc.at;
            continue;
        }
        def ch as string init $sc.toks[$ct].ch;
        def key as string init "{$ch}{$sc.toks[$ct].len0 % 3}{$sc.toks[$ct].canOpen}";
        def floor as int init $bottom;
        if (maps.has($floors, $key) and $floors[$key] > $floor) {
            $floor = $floors[$key];
        }
        def found as int init -1;
        $sc = prevAliveIn($sc, $cur - 1);
        def j as int init $sc.at;
        while ($j >= $floor) {
            def ot as int init $sc.ds[$j];
            if ($sc.toks[$ot].ch == $ch and $sc.toks[$ot].canOpen and
                compatible($sc.toks[$ot], $sc.toks[$ct])) {
                if (($ch != "^" and $ch != "~") or $sc.toks[$ot].len0 == 2 or
                    not spanHasSpace($sc.toks, $ot, $ct)) {
                    $found = $j;
                    break;
                }
            }
            $sc = prevAliveIn($sc, $j - 1);
            $j = $sc.at;
        }
        if ($found < 0) {
            $floors[$key] = $cur;
            if (not $sc.toks[$ct].canOpen) {
                $sc = retire($sc, $cur);
            }
            $sc = nextAliveIn($sc, $cur + 1);
            $cur = $sc.at;
            continue;
        }
        def ot2 as int init $sc.ds[$found];
        def count as int init 1;
        if ($ch == "*" or $ch == "_") {
            if ($sc.toks[$ot2].remain >= 2 and $sc.toks[$ct].remain >= 2) {
                $count = 2;
            }
        } elseif ($ch == "~" or $ch == "=") {
            $count = $sc.toks[$ot2].len0;
        }
        # Appended, innermost first; buildInline pushes them in reverse. Putting
        # each in front would copy the list per match, quadratic in a long run.
        $sc.toks[$ot2].opens[] = $count;
        $sc.toks[$ct].closes = $sc.toks[$ct].closes + 1;
        # Retire the alive delimiters between the pair (each dies once).
        $sc = nextAliveIn($sc, $found + 1);
        while ($sc.at < $cur) {
            def m as int init $sc.at;
            $sc = retire($sc, $m);
            $sc = nextAliveIn($sc, $m + 1);
        }
        $sc.toks[$ot2].remain = $sc.toks[$ot2].remain - $count;
        $sc.toks[$ct].remain = $sc.toks[$ct].remain - $count;
        if ($sc.toks[$ot2].remain == 0) {
            $sc = retire($sc, $found);
        }
        if ($sc.toks[$ct].remain == 0) {
            $sc = retire($sc, $cur);
            $sc = nextAliveIn($sc, $cur + 1);
            $cur = $sc.at;
        }
    }
    return retireFrom($sc, $bottom);
}

# --- the scan -----------------------------------------------------------

# backtickRuns lists the maximal runs of backticks in the text as parallel
# start / length lists.
def struct Runs {
    starts as list of int,
    lens as list of int
};

func backtickRuns(cs as list of string, ps as list of int) {
    def r as Runs;
    def k as int init 0;
    while ($k < len($ps)) {
        if ($cs[$ps[$k]] != "`") {
            $k = $k + 1;
            continue;
        }
        def s as int init $ps[$k];
        def e as int init $s;
        while ($e < len($cs) and $cs[$e] == "`") {
            $e = $e + 1;
        }
        $r.starts[] = $s;
        $r.lens[] = $e - $s;
        while ($k < len($ps) and $ps[$k] < $e) {
            $k = $k + 1;
        }
    }
    return $r;
}

# codeSpanText normalises a code span's content: line endings become spaces,
# and one space comes off each end when both ends have one (and it is not all
# spaces).
func codeSpanText(s as string) {
    def t as string init strings.replace($s, "\n", " ");
    if (len($t) >= 2 and strings.startsWith($t, " ") and strings.endsWith($t, " ") and
        strings.trim($t) != "") {
        return $t[1..len($t) - 1];
    }
    return $t;
}

# The characters the inline scan stops at; with maths on, `$` too.
def const INLINE_SPECIAL as string init '[\\`*_~=^!\[\]<&\n]';
def const INLINE_SPECIAL_MATH as string init '[\\`*_~=^!\[\]<&\n$]';

# mathEnd is the index just past the inline maths that opens at `i` (a `$` or
# `$$`), or -1 when it is not maths: `$` needs a non-space after it and its
# closer, the next unescaped `$`, a non-space before it and no digit after;
# `$$` closes at the next unescaped `$$`, with something between.
func mathEnd(cs as list of string, i as int) as int {
    def n as int init len($cs);
    def w as int init 1;
    if ($i + 1 < $n and $cs[$i + 1] == "$") {
        $w = 2;
    }
    def body as int init $i + $w;
    if ($body >= $n or $cs[$body] == "$" or ($w == 1 and isSpaceChar($cs[$body]))) {
        return -1;
    }
    def j as int init $body;
    while ($j < $n) {
        if ($cs[$j] == "\\") {
            $j = $j + 2;
            continue;
        }
        if ($cs[$j] == "$") {
            break;
        }
        $j = $j + 1;
    }
    if ($j >= $n) {
        return -1;
    }
    if ($w == 2) {
        if ($j + 1 < $n and $cs[$j + 1] == "$") {
            return $j + 2;
        }
        return -1;
    }
    if (isSpaceChar($cs[$j - 1]) or ($j + 1 < $n and regex.matches('^[0-9]$', $cs[$j + 1]))) {
        return -1;
    }
    return $j + 1;
}

# dollarRunEnd is the index just past the run of `$` at `i`.
func dollarRunEnd(cs as list of string, i as int) as int {
    def e as int init $i;
    while ($e < len($cs) and $cs[$e] == "$") {
        $e = $e + 1;
    }
    return $e;
}

# parseInline turns a block's raw text into inline nodes. `refs` holds the
# document's link reference definitions, and its footnote labels under
# noteKey; `math` reads `$` maths. More than `room` nodes is a "limit" error,
# raised while the text is scanned.
func parseInline(
    s as string,
    refs as map of string to list of string,
    line as int,
    math as bool,
    room as int) {
    def special as string init INLINE_SPECIAL;
    if ($math) {
        $special = INLINE_SPECIAL_MATH;
    }
    if (not regex.matches($special, $s)) {
        def plain as Inlines;
        if ($s != "") {
            $plain.nodes[] = textNode($s);
            $plain.cost = 1;
        }
        return $plain;
    }
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def ps as list of int init positionsOf($s, $special);
    def runs as Runs init backtickRuns($cs, $ps);
    # Backtick runs grouped by length, each list ascending, with a cursor per
    # length: closers are found in one forward pass however many openers fail.
    def byLen as map of string to list of int init {};
    for (def r in 0..len($runs.starts)) {
        def lk as string init "{$runs.lens[$r]}";
        if (not maps.has($byLen, $lk)) {
            $byLen[$lk] = [];
        }
        $byLen[$lk][] = $r;
    }
    def cursor as map of string to int init {};
    def gts as list of int init [];
    def lts as list of int init [];
    if (strings.contains($s, "<")) {
        $gts = positionsOf($s, '>');
        $lts = positionsOf($s, '<');
    }
    def cg as int init 0;
    def cl as int init 0;
    def tags as TagScan;
    # What reference links copied, in nodes of the budget.
    def copied as int init 0;
    def sc as IS;
    $sc.cs = $cs;
    $sc.line = $line;
    # Every `[` opener below index brLow on the bracket stack is inactive:
    # closing a link deactivates only those above it, so each opener is
    # deactivated at most once (walking the whole stack per link was
    # quadratic on links mixed with unclosed `[`).
    def brLow as int init 0;
    def i as int init 0;
    def buf as int init 0;
    def ai as int init 0;
    $ps[] = $n;
    while ($i < $n) {
        if (len($sc.toks) > MAX_INLINE_TOKENS) {
            mdLimit("a paragraph has over {MAX_INLINE_TOKENS} inline tokens");
        }
        if (len($sc.nodes) + $copied > $room) {
            nodesSpent();
        }
        while ($ps[$ai] < $i) {
            $ai = $ai + 1;
        }
        if ($ps[$ai] > $i) {
            $i = $ps[$ai];
            if ($i >= $n) {
                break;
            }
        }
        def c as string init $cs[$i];
        if ($c == "\\") {
            if ($i + 1 < $n and $cs[$i + 1] == "\n") {
                $sc = flush($sc, $buf, $i);
                $sc = putNode($sc, nodeOf("line_break"));
                $i = $i + 2;
                while ($i < $n and ($cs[$i] == " " or $cs[$i] == "\t")) {
                    $i = $i + 1;
                }
                $buf = $i;
                continue;
            }
            if ($i + 1 < $n and isAsciiPunct($cs[$i + 1])) {
                # The backslash goes; the character after it is text.
                $sc = hold($sc, $buf, $i);
                $buf = $i + 1;
                $i = $i + 2;
                continue;
            }
            $i = $i + 1;
            continue;
        }
        if ($c == "`") {
            def e as int init $i;
            while ($e < $n and $cs[$e] == "`") {
                $e = $e + 1;
            }
            def l as int init $e - $i;
            def lk as string init "{$l}";
            def close as int init -1;
            if (maps.has($byLen, $lk)) {
                def p as int init 0;
                if (maps.has($cursor, $lk)) {
                    $p = $cursor[$lk];
                }
                def cnt as int init len($byLen[$lk]);
                while ($p < $cnt and $runs.starts[$byLen[$lk][$p]] < $e) {
                    $p = $p + 1;
                }
                $cursor[$lk] = $p;
                if ($p < $cnt) {
                    $close = $runs.starts[$byLen[$lk][$p]];
                }
            }
            if ($close < 0) {
                $i = $e;
                continue;
            }
            $sc = flush($sc, $buf, $i);
            def cn as doctree.Node init nodeOf("codespan");
            $cn.text = codeSpanText(strings.join($cs[$e..$close], ""));
            $sc = putNode($sc, $cn);
            $i = $close + $l;
            $buf = $i;
            continue;
        }
        if ($c == "$") {
            # Only met with maths on: INLINE_SPECIAL has no `$`.
            def me as int init mathEnd($cs, $i);
            if ($me < 0) {
                # Not maths: the whole run of `$` is text.
                $i = dollarRunEnd($cs, $i);
                continue;
            }
            def w as int init 1;
            if ($cs[$i + 1] == "$") {
                $w = 2;
            }
            $sc = flush($sc, $buf, $i);
            def mn as doctree.Node init nodeOf("math_inline");
            $mn.text = strings.join($cs[$i + $w..$me - $w], "");
            $sc = putNode($sc, $mn);
            $i = $me;
            $buf = $i;
            continue;
        }
        if ($c == "*" or $c == "_" or $c == "~" or $c == "=" or $c == "^") {
            def e as int init $i;
            while ($e < $n and $cs[$e] == $c) {
                $e = $e + 1;
            }
            if (not isDelimRun($c, $e - $i)) {
                $i = $e;
                continue;
            }
            def before as string init "\n";
            if ($i > 0) {
                $before = $cs[$i - 1];
            }
            def after as string init "\n";
            if ($e < $n) {
                $after = $cs[$e];
            }
            def dt as Tok init delimTok($c, $e - $i, $before, $after);
            if ($dt.canOpen or $dt.canClose) {
                $sc = flush($sc, $buf, $i);
                $sc.nxt[] = len($sc.ds);
                $sc.prv[] = len($sc.ds);
                $sc.ds[] = len($sc.toks);
                $sc.toks[] = $dt;
                $buf = $e;
            }
            $i = $e;
            continue;
        }
        if ($c == "!" or $c == "[") {
            def image as bool init $c == "!";
            if ($image and ($i + 1 >= $n or $cs[$i + 1] != "[")) {
                $i = $i + 1;
                continue;
            }
            $sc = flush($sc, $buf, $i);
            def w as int init 1;
            if ($image) {
                $w = 2;
            }
            $sc.toks[] = textTok(strings.join($cs[$i..$i + $w], ""));
            def br as Bracket init Bracket{
                tok: len($sc.toks) - 1,
                image: $image,
                active: true,
                dsLen: len($sc.ds),
                pos: $i + $w
            };
            if ($sc.nbr < len($sc.brackets)) {
                $sc.brackets[$sc.nbr] = $br;
            } else {
                $sc.brackets[] = $br;
            }
            $sc.nbr = $sc.nbr + 1;
            $i = $i + $w;
            $buf = $i;
            continue;
        }
        if ($c == "]") {
            if ($sc.nbr == 0) {
                $i = $i + 1;
                continue;
            }
            def br as Bracket init $sc.brackets[$sc.nbr - 1];
            $sc.nbr = $sc.nbr - 1;
            if ($brLow > $sc.nbr) {
                $brLow = $sc.nbr;
            }
            if (not $br.active) {
                $i = $i + 1;
                continue;
            }
            # A footnote reference `[^label]` to a defined footnote is one node.
            def fkey as string init "";
            if ($br.pos < $i and $cs[$br.pos] == "^" and $i - $br.pos <= MAX_LABEL) {
                $fkey = noteKey(normLabel(strings.join($cs[$br.pos + 1..$i], "")));
                if (not maps.has($refs, $fkey)) {
                    $fkey = "";
                }
            }
            if ($fkey != "" and not $br.image) {
                $sc = putNoteRef($sc, $br, $refs[$fkey][0]);
                $i = $i + 1;
                $buf = $i;
                continue;
            }
            def url as string init "";
            def title as string init "";
            def end as int init -1;
            if ($i + 1 < $n and $cs[$i + 1] == "(") {
                def lt as LinkTail init linkTail($cs, $i + 1);
                if ($lt.ok) {
                    $url = $lt.url;
                    $title = $lt.title;
                    $end = $lt.end;
                }
            }
            if ($end < 0 and $i - $br.pos <= MAX_LABEL) {
                def key as string init normLabel(strings.join($cs[$br.pos..$i], ""));
                def after as int init $i + 1;
                if ($i + 1 < $n and $cs[$i + 1] == "[") {
                    def lab as LabelScan init scanLabel($cs, $i + 1);
                    if ($lab.ok) {
                        $after = $lab.end;
                        if (strings.trim($lab.label) != "") {
                            $key = normLabel($lab.label);
                        }
                    }
                }
                if ($key != "" and maps.has($refs, $key)) {
                    $url = $refs[$key][0];
                    $title = $refs[$key][1];
                    $end = $after;
                    $copied = $copied + (len($url) + len($title)) // REF_COPY_CHARS;
                }
            }
            if ($end < 0 and $fkey != "") {
                # `![^label]` that is no image: a `!`, then the reference.
                $sc = putNoteRef($sc, $br, $refs[$fkey][0]);
                $i = $i + 1;
                $buf = $i;
                continue;
            }
            if ($end < 0) {
                $i = $i + 1;
                continue;
            }
            $sc = flush($sc, $buf, $i);
            $sc = processEmphasis($sc, $br.dsLen);
            def tmpl as doctree.Node init nodeOf("link");
            if ($br.image) {
                $tmpl = nodeOf("image");
            }
            $tmpl.url = $url;
            $tmpl.title = $title;
            def ae as int init attrBraceEnd($cs, $end, $n);
            if ($ae >= 0) {
                $tmpl.attrs = parseAttrList(strings.join($cs[$end + 1..$ae], ""));
                checkAlignAt($tmpl.attrs, $cs, $end, $sc.line);
                $end = $ae + 1;
            }
            $sc.toks[$br.tok].kind = "open";
            $sc.toks[$br.tok].node = len($sc.nodes);
            $sc.nodes[] = $tmpl;
            def closeT as Tok;
            $closeT.kind = "close";
            $sc.toks[] = $closeT;
            if (not $br.image) {
                # No links inside a link: the `[` openers below go inactive.
                for (def b in $brLow..$sc.nbr) {
                    if (not $sc.brackets[$b].image) {
                        $sc.brackets[$b].active = false;
                    }
                }
                $brLow = $sc.nbr;
            }
            $i = $end;
            $buf = $i;
            continue;
        }
        if ($c == "<") {
            while ($cg < len($gts) and $gts[$cg] < $i) {
                $cg = $cg + 1;
            }
            if ($cg >= len($gts)) {
                $i = $i + 1;
                continue;
            }
            def gt as int init $gts[$cg];
            while ($cl < len($lts) and $lts[$cl] <= $i) {
                $cl = $cl + 1;
            }
            def hend as int init $i;
            if ($cl >= len($lts) or $lts[$cl] > $gt) {
                # No `<` before the next `>`: an autolink, or a plain tag.
                def win as string init strings.join($cs[$i..$gt + 1], "");
                def um as regex.Match init regex.find(URI_AUTOLINK_RE, $win);
                def em as regex.Match init regex.find(EMAIL_AUTOLINK_RE, $win);
                if ($um.start == 0 or $em.start == 0) {
                    $sc = flush($sc, $buf, $i);
                    def ln as doctree.Node init nodeOf("link");
                    if ($um.start == 0) {
                        $ln.url = $um.groups[0];
                        $ln.children = [textNode($um.groups[0])];
                    } else {
                        $ln.url = "mailto:" + $em.groups[0];
                        $ln.children = [textNode($em.groups[0])];
                    }
                    $sc = putNode($sc, $ln);
                    $i = $gt + 1;
                    $buf = $i;
                    continue;
                }
                if (regex.matches(INLINE_TAG_RE, $win)) {
                    $hend = $gt + 1;
                }
            }
            if ($hend == $i) {
                $tags = rawHtmlEnd($s, $cs, $i, $gt, $tags);
                $hend = $tags.end;
            }
            if ($hend > $i) {
                # Raw HTML: one html_inline node, its markup not parsed (the
                # renderer escapes it unless raw HTML is allowed).
                $sc = flush($sc, $buf, $i);
                def hn as doctree.Node init nodeOf("html_inline");
                $hn.text = strings.join($cs[$i..$hend], "");
                $sc = putNode($sc, $hn);
                $i = $hend;
                $buf = $i;
                continue;
            }
            $i = $i + 1;
            continue;
        }
        if ($c == "&") {
            def lim as int init math.min($n, $i + 34);
            def semi as int init -1;
            for (def q in $i + 1..$lim) {
                if ($cs[$q] == ";") {
                    $semi = $q;
                    break;
                }
            }
            if ($semi > $i + 1) {
                def name as string init strings.join($cs[$i + 1..$semi], "");
                def ch2 as string init "";
                if (regex.matches(
                    '^(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31})$',
                    $name)) {
                    $ch2 = entityChar($name);
                    if ($ch2 == "" and strings.startsWith($name, "#")) {
                        $ch2 = "�";
                    }
                }
                if ($ch2 != "") {
                    $sc = hold($sc, $buf, $i);
                    $sc.pend[] = $ch2;
                    $i = $semi + 1;
                    $buf = $i;
                    continue;
                }
            }
            $i = $i + 1;
            continue;
        }
        if ($c == "\n") {
            # Trailing spaces end the line; two or more make a hard break.
            def tail as int init $i;
            while ($tail > $buf and $cs[$tail - 1] == " ") {
                $tail = $tail - 1;
            }
            def hard as bool init $i - $tail >= 2;
            if ($hard) {
                $sc = flush($sc, $buf, $tail);
                $sc = putNode($sc, nodeOf("line_break"));
            } else {
                $sc = hold($sc, $buf, $tail);
                $sc.pend[] = " ";
            }
            $i = $i + 1;
            while ($i < $n and ($cs[$i] == " " or $cs[$i] == "\t")) {
                $i = $i + 1;
            }
            $buf = $i;
            continue;
        }
        $i = $i + 1;
    }
    $sc = flush($sc, $buf, $n);
    $sc = processEmphasis($sc, 0);
    def built as list of doctree.Node init buildInline($sc.toks, $sc.nodes);
    def cost as int init $copied;
    for (def x in $built) {
        $cost = $cost + countNodes($x);
    }
    if ($cost > $room) {
        nodesSpent();
    }
    return Inlines{nodes: $built, cost: $cost};
}

# noteKey is a footnote label's key among the link references: no link label
# has a line end once normalised.
func noteKey(label as string) {
    return "\n" + $label;
}

# putNoteRef makes the text since bracket `br` a reference to the footnote
# `label`; an image's bracket leaves its `!` as text.
func putNoteRef(sc as IS, br as Bracket, label as string) { # lint-disable: L205
    def fr as doctree.Node init nodeOf("footnote_ref");
    $fr.attrs = {"md-label": $label};
    $sc.pend = [];
    for (def q in $br.tok..len($sc.toks)) {
        $sc.toks[$q] = textTok("");
    }
    if ($br.image) {
        $sc.toks[$br.tok].text = "!";
    }
    $sc = retireFrom($sc, $br.dsLen);
    $sc = putNode($sc, $fr);
    return $sc;
}

# rawHtmlEnd finds the end of the raw inline HTML (a tag, comment, processing
# instruction, declaration or CDATA section) starting at i, left in `ts.end`:
# i when there is none. `gt` is the next `>`. Call it as `$ts = rawHtmlEnd(...)`.
func rawHtmlEnd(s as string, cs as list of string, i as int, gt as int, ts as TagScan) {
    $ts.end = $i;
    def c1 as string init $cs[$i + 1];
    if ($c1 != "!" and $c1 != "?") {
        # Assigned, not returned: `ts` is then updated in place.
        $ts = tagEnd($s, $cs, $i, $ts);
        return $ts;
    }
    def head as string init strings.join($cs[$i..math.min($i + 9, len($cs))], "");
    def close as string init "?>";
    def from as int init $i + 2;
    if (strings.startsWith($head, "<!--")) {
        if ($cs[$i + 4..math.min($i + 5, len($cs))] == [">"]) {
            $ts.end = $i + 5;
            return $ts;
        }
        if ($cs[$i + 4..math.min($i + 6, len($cs))] == ["-", ">"]) {
            $ts.end = $i + 6;
            return $ts;
        }
        $close = "-->";
        $from = $i + 4;
    } elseif ($head == "<![CDATA[") {
        $close = "]]>";
        $from = $i + 9;
    } elseif ($c1 == "!") {
        if (regex.matches('^<![A-Za-z]', $head)) {
            $ts.end = $gt + 1;
        }
        return $ts;
    }
    if (maps.has($ts.gone, $close)) {
        return $ts;
    }
    def e as int init strings.indexOf($s, $close, $from);
    if ($e < 0) {
        $ts.gone[$close] = true;
        return $ts;
    }
    $ts.end = $e + len($close);
    return $ts;
}

# isTagSpace is the white space inside a tag.
func isTagSpace(c as string) {
    return $c == " " or $c == "\n" or $c == "\t" or $c == "\r" or $c == "\u000C";
}

# nameEnd is the index past the characters of cs from i that match `re`.
func nameEnd(cs as list of string, i as int, re as string) {
    def j as int init $i;
    while ($j < len($cs) and regex.matches($re, $cs[$j])) {
        $j = $j + 1;
    }
    return $j;
}

# tagEnd is rawHtmlEnd of an open or closing tag, as INLINE_TAG_RE reads one,
# whatever its quoted values hold. Whether a tag can be completed from the end
# of a name or value depends on that position alone, so each position that
# fails is read once.
func tagEnd(s as string, cs as list of string, i as int, ts as TagScan) { # lint-disable: L205
    def n as int init len($cs);
    def j as int init $i + 1;
    def closing as bool init $cs[$j] == "/";
    if ($closing) {
        $j = $j + 1;
    }
    if ($j >= $n or not regex.matches('^[A-Za-z]$', $cs[$j])) {
        return $ts;
    }
    $j = nameEnd($cs, $j, '^[A-Za-z0-9-]$');
    def seen as list of int init [];
    while ($j < $n and not maps.has($ts.dead, $j)) {
        $seen[] = $j;
        def k as int init $j;
        while ($k < $n and isTagSpace($cs[$k])) {
            $k = $k + 1;
        }
        if ($k < $n and $cs[$k] == ">") {
            $ts.end = $k + 1;
            return $ts;
        }
        if ($closing) {
            return $ts;
        }
        if ($k + 1 < $n and $cs[$k] == "/" and $cs[$k + 1] == ">") {
            $ts.end = $k + 2;
            return $ts;
        }
        if ($k == $j or $k >= $n or not regex.matches('^[A-Za-z_:]$', $cs[$k])) {
            break;
        }
        $j = nameEnd($cs, $k, '^[A-Za-z0-9_.:-]$');
        $k = $j;
        while ($k < $n and isTagSpace($cs[$k])) {
            $k = $k + 1;
        }
        if ($k >= $n or $cs[$k] != "=") {
            continue;
        }
        $k = $k + 1;
        while ($k < $n and isTagSpace($cs[$k])) {
            $k = $k + 1;
        }
        if ($k >= $n) {
            break;
        }
        def q as string init $cs[$k];
        if ($q == "\"" or $q == "'") {
            def e as int init -1;
            if (not maps.has($ts.gone, $q)) {
                $e = strings.indexOf($s, $q, $k + 1);
            }
            if ($e < 0) {
                $ts.gone[$q] = true;
                break;
            }
            $j = $e + 1;
        } else {
            $j = nameEnd($cs, $k, '^[^\s"' + "'" + '=<>`]$');
            if ($j == $k) {
                break;
            }
        }
    }
    for (def p in $seen) {
        $ts.dead[$p] = true;
    }
    return $ts;
}

# --- building the nodes -----------------------------------------------

# buildInline nests the tokens' nodes: an "open" or a delimiter's opens push
# a node, a "close" or a delimiter's closes pop one into its parent. An image
# pops to its alt text.
func buildInline(toks as list of Tok, nodes as list of doctree.Node) {
    def stk as list of doctree.Node init [nodeOf("root")];
    def d as int init 1;
    # Adjacent text for the stack top collects in `pend` and becomes one text
    # node when anything else comes: joined once, not grown with `+` per piece.
    def pend as list of string init [];
    for (def t in $toks) {
        if ($t.kind == "text") {
            if ($t.text != "") {
                $pend[] = $t.text;
            }
            continue;
        }
        if ($t.kind == "node") {
            if (len($pend) > 0) {
                $stk = flushText($stk, $d, $pend);
                $pend = [];
            }
            $stk[$d - 1].children[] = $nodes[$t.node];
            continue;
        }
        def pops as int init $t.closes;
        if ($t.kind == "close") {
            $pops = 1;
        }
        # Flush only when the stack top changes: a delimiter left unmatched is
        # text and joins `pend`, so a run of them makes one join, where a flush
        # per delimiter grew the last text node with `+`, quadratic in the run.
        if ($pops > 0 and $d > 1 and len($pend) > 0) {
            $stk = flushText($stk, $d, $pend);
            $pend = [];
        }
        for (def q in 0..$pops) {
            if ($d <= 1) {
                break;
            }
            def done as doctree.Node init $stk[$d - 1];
            $d = $d - 1;
            if ($done.kind == "image") {
                $done.text = doctree.text($done);
                $done.children = [];
            }
            $stk[$d - 1].children[] = $done;
        }
        if ($t.kind == "delim" and $t.remain > 0) {
            $pend[] = strings.replicate($t.ch, $t.remain);
        }
        # A delimiter's opens are innermost first, so the outermost is pushed first.
        def pushes as int init len($t.opens);
        if ($t.kind == "open") {
            $pushes = 1;
        }
        if ($pushes > 0 and len($pend) > 0) {
            $stk = flushText($stk, $d, $pend);
            $pend = [];
        }
        for (def pq in 0..$pushes) {
            def o as doctree.Node;
            if ($t.kind == "open") {
                $o = $nodes[$t.node];
            } else {
                $o = emphasisNode($t.ch, $t.opens[$pushes - 1 - $pq]);
            }
            if ($d > INLINE_MAX_DEPTH) {
                mdLimit("inline nesting too deep (over {INLINE_MAX_DEPTH} levels)");
            }
            if ($d < len($stk)) {
                $stk[$d] = $o;
            } else {
                $stk[] = $o;
            }
            $d = $d + 1;
        }
    }
    if (len($pend) > 0) {
        $stk = flushText($stk, $d, $pend);
    }
    return $stk[0].children;
}

# flushText appends the pending text pieces to the children of stack level
# d - 1 as one text node, merged into a text node already last there. Call it
# as `$stk = flushText($stk, d, pend);`.
func flushText(stk as list of doctree.Node, d as int, pend as list of string) { # lint-disable: L205
    def joined as string init strings.join($pend, "");
    def lt as int init len($stk[$d - 1].children) - 1;
    if ($lt >= 0 and $stk[$d - 1].children[$lt].kind == "text") {
        $stk[$d - 1].children[$lt].text = $stk[$d - 1].children[$lt].text + $joined;
    } else {
        $stk[$d - 1].children[] = textNode($joined);
    }
    return $stk;
}
