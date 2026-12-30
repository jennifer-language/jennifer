# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.27.0
#
# rst_inline.inc.j - the inline markup scanner of the rst module. Included
# (textual splice) into rst.j; it declares no `use` of its own and relies on the
# includer's imports (`strings`, `regex`, `convert`, the `doctree` alias) and helpers
# (`mk`, `textOf`, `withChildren`, `diagNode`). Private to the rst module.
#
# rST inline markup is recognised by context, not by delimiters alone: a
# start-string must follow whitespace or one of a few punctuation characters and
# be followed by non-whitespace, and an end-string the mirror image. Inline
# markup does not nest. The scanner visits only the candidate characters, found
# in one native regex pass; plain text between them is copied as a slice, and
# checked once for standalone URLs and email addresses.
#
# References come out as `rst_ref` placeholders (see rst_refs.inc.j), resolved
# once the whole document has been read.

# What may come right before an inline markup start-string (besides whitespace
# and the start of the text), and right after an end-string (besides whitespace
# and the end of the text). ASCII plus the common Unicode quotes and dashes.
def const START_PRECEDERS as string init '-:/"([{<' +
    "'‘“«‹‐‑‒–—";
def const END_FOLLOWERS as string init '-:/".,;!?)]}>\' +
    "'’”»›‐‑‒–—";
# A start-string right after an opener must not be followed by its closer
# (`"*"` is a quoted asterisk, not emphasis).
def const OPENERS as string init '"([{<' + "'‘“«‹";
def const CLOSERS as string init '")]}>' + "'’”»›";

# The characters that can begin inline markup, a reference or an escape.
def const MARKUP_CHARS_RE as string init '[*`\\_\[|:]';
# A simple reference name at the end of a run of text (`name` in `name_`):
# words joined by single `-`, `.`, `_`, `+` or `:`.
def const REFNAME_TAIL_RE as string init '(?:[\pL\pN]+[-._+:])*[\pL\pN]+$';
def const ROLE_PREFIX_RE as string init '^:([A-Za-z0-9]+(?:[-_+:.][A-Za-z0-9]+)*):`';
def const ROLE_SUFFIX_RE as string init '^:([A-Za-z0-9]+(?:[-_+:.][A-Za-z0-9]+)*):';
def const NOTE_LABEL_RE as string init '^(?:[0-9]+|#|\*|#?[\pL\pN]+(?:[-._+:][\pL\pN]+)*)$';
# Standalone hyperlinks: a URI with a known scheme, or an email address. The
# last character may not be trailing punctuation.
def const LINK_RE as string init '(?:(?:https?|ftps?|sftp|file|news|nntp|telnet|irc|git|ssh)://' +
    '[^\s<>"\x60]*[^\s<>"\x60.,;:!?)\]}\x27]|mailto:[^\s<>"@]+@[^\s<>"]*[^\s<>".,;:!?)\]}\x27]' +
    '|[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)';

# One recognised (or rejected) piece of inline markup at a position. A rejected
# start-string has ok false and `next` past it, so it is kept as text. `from`
# is where the markup really starts when that is before the candidate character
# (a `name_` reference is found at its `_`). `severity` / `warn` carry a problem.
# `dead` lists the positions an unsuccessful end-string search walked through,
# all known to lead to the end of the text without an end-string (as memo
# keys, see deadKey).
def struct InlineScan {
    ok as bool,
    node as doctree.Node,
    from as int,
    next as int,
    severity as string,
    warn as string,
    dead as list of int
};

func noScan(next as int) {
    return InlineScan{
        ok: false,
        node: mk("text"),
        from: -1,
        next: $next,
        severity: "",
        warn: "",
        dead: []
    };
}

func gotScan(node as doctree.Node, next as int) {
    return InlineScan{
        ok: true,
        node: $node,
        from: -1,
        next: $next,
        severity: "",
        warn: "",
        dead: []
    };
}

func badScan(next as int, severity as string, warn as string) {
    return InlineScan{
        ok: false,
        node: mk("text"),
        from: -1,
        next: $next,
        severity: $severity,
        warn: $warn,
        dead: []
    };
}

# End-string searches walk the text from just past a start-string, stepping
# over backslash escapes. Whether a position ends the markup depends only on the
# position and the kind of end-string looked for, so once a walk through a
# position reached the end of the text unmatched, every later walk of the same
# kind that reaches it fails too. The memo maps deadKey(kind, n, position) to
# true for those positions; it keeps a run of unmatched openers linear.
def const END_STAR as int init 0;
def const END_STRONG as int init 1;
def const END_LITERAL as int init 2;
def const END_TICK as int init 3;
def const END_ROLE_TICK as int init 4;
def const END_TARGET as int init 5;

func deadKey(kind as int, n as int, p as int) {
    return $kind * ($n + 1) + $p;
}

func endKind(start as string) {
    match ($start) {
        when "*" { return END_STAR; }
        when "**" { return END_STRONG; }
    }
    return END_LITERAL;
}

# deadScan is badScan carrying the positions its walk went through.
func deadScan(next as int, warn as string, dead as list of int) {
    def sc as InlineScan init badScan($next, "warning", $warn);
    $sc.dead = $dead;
    return $sc;
}

# refNode builds an rst_ref placeholder.
func refNode(
    lang as string,
    name as string,
    url as string,
    kids as list of doctree.Node,
    raw as string) {
    def n as doctree.Node init withChildren("rst_ref", $kids);
    $n.lang = $lang;
    $n.text = $name;
    $n.url = $url;
    $n.attrs = {"raw": $raw, "suffix": ""};
    return $n;
}

# inlineNodes parses a run of text (a paragraph's lines joined with spaces) into
# inline nodes. `line` is the source line the text starts on, for diagnostics;
# `count` the nodes the document holds before it, for the node budget.
func inlineNodes(text as string, line as int, count as int) {
    def marks as list of regex.Match init regex.findAll(MARKUP_CHARS_RE, $text);
    if (len($marks) == 0) {
        return plainNodes($text, $count);
    }
    def counted as int init 0;
    def cs as list of string init strings.chars($text);
    def n as int init len($cs);
    def out as list of doctree.Node init [];
    def buf as list of string init [];
    def i as int init 0;
    def dead as map of int to bool init {};
    for (def m in $marks) {
        def p as int init $m.start;
        if ($p < $i) {
            # Already consumed, by an escape or by markup that started earlier.
            continue;
        }
        while ($counted < len($out)) {
            $count = addCount($count, $out[$counted]);
            $counted = $counted + 1;
        }
        if ($cs[$p] == "_" and not ($p + 1 < $n and $cs[$p + 1] == "`")) {
            # A `name_` reference is only seen at its `_`: the name is the tail
            # of the plain text run before it.
            def nr as InlineScan init scanNameRef($cs, $p, $i, $line);
            if ($nr.ok) {
                $buf[] = strings.join($cs[$i..$nr.from], "");
                $out = flushText($out, $buf, $count);
                $buf = [];
                $out[] = $nr.node;
                $i = $nr.next;
            }
            continue;
        }
        if ($p > $i) {
            $buf[] = strings.join($cs[$i..$p], "");
        }
        if ($cs[$p] == "\\") {
            # An escaped character is literal and an escaped space disappears,
            # once plainNodes has looked for standalone links: the escape
            # stays in the buffer until then.
            if ($p + 1 < $n) {
                $buf[] = "\\" + $cs[$p + 1];
            }
            $i = $p + 2;
            continue;
        }
        def sc as InlineScan init scanAt($cs, $p, $line, $dead);
        for (def k in $sc.dead) {
            $dead[$k] = true;
        }
        if ($sc.warn != "") {
            $out = flushText($out, $buf, $count);
            $buf = [];
            $out[] = diagNode($sc.severity, $line, $sc.warn);
        }
        if (not $sc.ok) {
            $buf[] = strings.join($cs[$p..$sc.next], "");
            $i = $sc.next;
            continue;
        }
        $out = flushText($out, $buf, $count);
        $buf = [];
        $out[] = $sc.node;
        $i = $sc.next;
    }
    if ($i < $n) {
        $buf[] = strings.join($cs[$i..$n], "");
    }
    $out = flushText($out, $buf, $count);
    return $out;
}

# flushText appends the pending plain text (with any standalone links in it) to
# the output. Call it as `$out = flushText($out, $buf, $count);`.
func flushText( # lint-disable: L205
    out as list of doctree.Node,
    buf as list of string,
    count as int) {
    if (len($buf) == 0) {
        return $out;
    }
    for (def x in plainNodes(strings.join($buf, ""), $count)) {
        $out[] = $x;
    }
    return $out;
}

# plainNodes turns plain text into text nodes, with standalone URIs and email
# addresses as links. A link must start where inline markup could. In `text`
# a backslash escapes the character after it (inlineNodes leaves every escape
# there), see escapedNodes.
func plainNodes(text as string, count as int) {
    if ($text == "") {
        return [];
    }
    if (strings.contains($text, "\\")) {
        return escapedNodes($text, $count);
    }
    if (not (strings.contains($text, ":") or strings.contains($text, "@"))) {
        return [textOf($text)];
    }
    def out as list of doctree.Node init [];
    def at as int init 0;
    for (def m in regex.findAll(LINK_RE, $text)) {
        if ($m.start > 0 and not linkMayStart($text[$m.start - 1..$m.start])) {
            continue;
        }
        if ($m.start > $at) {
            $out[] = textOf($text[$at..$m.start]);
        }
        $count = addNodes($count, 3);
        def url as string init $m.text;
        if (not strings.contains($url, ":")) {
            $url = "mailto:" + $url;
        }
        $out[] = linkNode($url, [textOf($m.text)]);
        $at = $m.end;
    }
    if ($at < len($text)) {
        $out[] = textOf($text[$at..]);
    }
    return $out;
}

# escapedNodes is plainNodes of text holding escapes, which docutils keeps
# while it looks for standalone links: an escaped space is a space there (it
# disappears after), a URI cannot start on an escaped character or have one in
# its scheme, an email address cannot have an escaped `@`, and any other
# escaped character may be part of a link.
func escapedNodes(text as string, count as int) {
    def cs as list of string init strings.chars($text);
    def vis as list of string init [];
    def esc as list of bool init [];
    def k as int init 0;
    while ($k < len($cs)) {
        if ($cs[$k] == "\\") {
            if ($k + 1 < len($cs)) {
                $vis[] = $cs[$k + 1];
                $esc[] = true;
            }
            $k = $k + 2;
            continue;
        }
        $vis[] = $cs[$k];
        $esc[] = false;
        $k = $k + 1;
    }
    def out as list of doctree.Node init [];
    def at as int init 0;
    for (def lk in escapedLinks($vis, $esc)) {
        if ($lk.start > $at) {
            $out[] = textOf(unescapedRun($vis, $esc, $at, $lk.start));
        }
        $count = addNodes($count, 3);
        def shown as string init strings.join($vis[$lk.start..$lk.stop], "");
        def url as string init $shown;
        if (not strings.contains($url, ":")) {
            $url = "mailto:" + $url;
        }
        $out[] = linkNode($url, [textOf($shown)]);
        $at = $lk.stop;
    }
    if ($at < len($vis)) {
        def rest as string init unescapedRun($vis, $esc, $at, len($vis));
        if ($rest != "") {
            $out[] = textOf($rest);
        }
    }
    return $out;
}

# escapedLinks finds the links escapedNodes makes: LINK_RE's matches that start
# where a link may and have no escape docutils refuses. A match refused leaves
# the text after its first character to be searched again (`mailto\:x@y.z`
# holds the address `x@y.z`), so the text is read once from one link head
# (`scheme://`, `mailto:` or `@`) to the next instead of matching each time.
func escapedLinks(vis as list of string, esc as list of bool) as list of Span {
    def out as list of Span init [];
    def d as string init strings.join($vis, "");
    if (not (strings.contains($d, ":") or strings.contains($d, "@"))) {
        return $out;
    }
    def at as int init 0;
    # The link run (what a link's text may hold) around the last head, for a
    # URI and for a `mailto:`: its end, and the end of the link in it.
    def uri as LinkRun init LinkRun{stop: 0, last: 0, at: -1};
    def mail as LinkRun init LinkRun{stop: 0, last: 0, at: -1};
    for (def h in regex.findAll(LINK_HEAD_RE, $d)) {
        if ($h.start < $at) {
            continue;
        }
        if ($h.text == "@") {
            def a as Span init addressAt($vis, $esc, $h.start, $at);
            if ($a.stop > $a.start) {
                $out[] = $a;
                $at = $a.stop;
            }
            continue;
        }
        if (not linkStartsAt($vis, $h.start) or hasEscape($esc, $h.start, $h.end)) {
            continue;
        }
        def stop as int init 0;
        if ($h.text == "mailto:") {
            if ($h.end > $mail.stop) {
                $mail = linkRun($vis, $h.end, '\s<>"');
            }
            if ($mail.at >= 0 and $mail.at < $h.end) {
                $mail.at = lists.indexOf($vis[$h.end..$mail.stop], "@");
                if ($mail.at >= 0) {
                    $mail.at = $mail.at + $h.end;
                }
            }
            # An address needs a character on either side of its `@`.
            if ($mail.at > $h.end and $mail.last > $mail.at + 1) {
                $stop = $mail.last;
            }
        } else {
            if ($h.end > $uri.stop) {
                $uri = linkRun($vis, $h.end, '\s<>"\x60');
            }
            if ($uri.last > $h.end) {
                $stop = $uri.last;
            }
        }
        if ($stop > 0) {
            $out[] = Span{start: $h.start, stop: $stop};
            $at = $stop;
        }
    }
    return $out;
}

# The start of a URI or `mailto:` address, or an address's `@`.
def const LINK_HEAD_RE as string init '(?:https?|ftps?|sftp|file|news|nntp|telnet|irc|git|ssh)://' +
    '|mailto:|@';

# A run of the characters a link may hold: the index after it, the index after
# its last character that may end a link, and its first `@` (-1 for none).
def struct LinkRun {
    stop as int,
    last as int,
    at as int
};

# linkRun reads the link run from `from` on, up to a character of the regular
# expression class `stops`.
func linkRun(vis as list of string, from as int, stops as string) as LinkRun {
    def run as LinkRun init LinkRun{stop: $from, last: $from, at: -1};
    def width as int init 128;
    def n as int init len($vis);
    while ($run.stop < $n) {
        def to2 as int init minInt($n, $run.stop + $width);
        def piece as string init strings.join($vis[$run.stop..$to2], "");
        def m as regex.Match init regex.find("^[^" + $stops + "]*", $piece);
        if ($run.at < 0) {
            def a as int init strings.indexOf($m.text, "@");
            if ($a >= 0) {
                $run.at = $run.stop + $a;
            }
        }
        def good as regex.Match init regex.find('^.*[^.,;:!?)\]}\x27]', $m.text);
        if ($good.start == 0) {
            $run.last = $run.stop + $good.end;
        }
        $run.stop = $run.stop + $m.end;
        if ($run.stop < $to2) {
            break;
        }
        $width = $width * 2;
    }
    return $run;
}

# addressAt is the email address whose `@` is at `a`, starting no earlier than
# `from`, or an empty span.
func addressAt(vis as list of string, esc as list of bool, a as int, from as int) as Span {
    def none as Span init Span{start: 0, stop: 0};
    if ($esc[$a]) {
        return $none;
    }
    # The earliest place in the characters before the `@` a link may start at.
    def start as int init -1;
    def k as int init $a - 1;
    while ($k >= $from and strings.contains(ADDRESS_CHARS, $vis[$k])) {
        if (linkStartsAt($vis, $k)) {
            $start = $k;
        }
        $k = $k - 1;
    }
    if ($start < 0) {
        return $none;
    }
    def stop as int init $a + 1;
    while ($stop < len($vis) and strings.contains(DOMAIN_CHARS, $vis[$stop])) {
        $stop = $stop + 1;
    }
    def m as regex.Match init regex.find(
        '^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+',
        strings.join($vis[$a + 1..$stop], ""));
    if ($m.start != 0) {
        return $none;
    }
    return Span{start: $start, stop: $a + 1 + $m.end};
}

def const DOMAIN_CHARS as string init "ABCDEFGHIJKLMNOPQRSTUVWXYZ" +
    "abcdefghijklmnopqrstuvwxyz0123456789-.";
def const ADDRESS_CHARS as string init DOMAIN_CHARS + "_%+";

func linkStartsAt(vis as list of string, k as int) as bool {
    return $k == 0 or linkMayStart($vis[$k - 1]);
}

func hasEscape(esc as list of bool, from as int, to2 as int) as bool {
    for (def k in $from..$to2) {
        if ($esc[$k]) {
            return true;
        }
    }
    return false;
}

# unescapedRun is vis[from..to2] less its escaped spaces.
func unescapedRun(vis as list of string, esc as list of bool, from as int, to2 as int) {
    def out as list of string init [];
    for (def k in $from..$to2) {
        if (not ($esc[$k] and $vis[$k] == " ")) {
            $out[] = $vis[$k];
        }
    }
    return strings.join($out, "");
}

func linkMayStart(before as string) {
    return $before == " " or strings.contains(START_PRECEDERS, $before);
}

# scanAt dispatches on the candidate character at p.
func scanAt(cs as list of string, p as int, line as int, dead as map of int to bool) {
    match ($cs[$p]) {
        when "*", "`" { return scanMarkup($cs, $p, $line, $dead); }
        when "_" { return scanInlineTarget($cs, $p, $line, $dead); }
        when "[" { return scanNoteRef($cs, $p, $line); }
        when "|" { return scanSubstRef($cs, $p, $line); }
        when ":" { return scanRolePrefix($cs, $p, $line, $dead); }
    }
    return noScan($p + 1);
}

# startString is the inline start-string at i: `**`, `*`, ``` `` ``` or `` ` ``.
func startString(cs as list of string, i as int) {
    def c as string init $cs[$i];
    if ($i + 1 < len($cs) and $cs[$i + 1] == $c) {
        return $c + $c;
    }
    return $c;
}

# startAllowed applies the start-string context rules to a start-string of
# length sl at i: preceded by the start of the text, whitespace or a
# START_PRECEDERS character; followed by non-whitespace; and not a quoted
# start-string (an opener before, its closer after).
func startAllowed(cs as list of string, i as int, sl as int) {
    def n as int init len($cs);
    if ($i + $sl >= $n) {
        return false;
    }
    def after as string init $cs[$i + $sl];
    if ($after == " ") {
        return false;
    }
    if ($i == 0) {
        return true;
    }
    def before as string init $cs[$i - 1];
    if ($before == " ") {
        return true;
    }
    if (not strings.contains(START_PRECEDERS, $before)) {
        return false;
    }
    def o as int init strings.indexOf(OPENERS, $before);
    return $o < 0 or strings.indexOf(CLOSERS, $after) != $o;
}

# endAllowed applies the end-string context rules at an end-string that starts
# at j and is followed by position f: not preceded by whitespace, and followed by
# the end of the text, whitespace or an END_FOLLOWERS character.
func endAllowed(cs as list of string, j as int, f as int) {
    if ($cs[$j - 1] == " ") {
        return false;
    }
    return followAllowed($cs, $f);
}

func followAllowed(cs as list of string, f as int) {
    if ($f >= len($cs)) {
        return true;
    }
    def after as string init $cs[$f];
    return $after == " " or strings.contains(END_FOLLOWERS, $after);
}

# scanMarkup reads the emphasis, strong, literal or interpreted text whose
# start-string is at i.
func scanMarkup(cs as list of string, i as int, line as int, dead as map of int to bool) {
    def n as int init len($cs);
    def start as string init startString($cs, $i);
    def sl as int init len($start);
    if (not startAllowed($cs, $i, $sl)) {
        return noScan($i + $sl);
    }
    if ($start == "`") {
        return scanInterpreted($cs, $i, $i + 1, "", $line, $dead);
    }
    def literal as bool init $start == "``";
    def kind as int init endKind($start);
    def walked as list of int init [];
    # The content is not empty: the search starts past its first character
    # (past both when that is an escape).
    def j as int init $i + $sl + 1;
    if ($cs[$i + $sl] == "\\" and not $literal) {
        $j = $j + 1;
    }
    while ($j + $sl <= $n) {
        def key as int init deadKey($kind, $n, $j);
        if (maps.has($dead, $key)) {
            break;
        }
        $walked[] = $key;
        def c as string init $cs[$j];
        if ($c == "\\" and not $literal) {
            $j = $j + 2;
            continue;
        }
        if ($c == $start[0..1] and strings.join($cs[$j..$j + $sl], "") == $start and
            endAllowed($cs, $j, $j + $sl)) {
            return gotScan(simpleMarkup($start, $cs[$i + $sl..$j]), $j + $sl);
        }
        $j = $j + 1;
    }
    return deadScan(
        $i + $sl,
        "Inline " + markupName($start) + " start-string without end-string.",
        $walked);
}

func markupName(start as string) {
    match ($start) {
        when "**" { return "strong"; }
        when "*" { return "emphasis"; }
        when "``" { return "literal"; }
    }
    return "interpreted text or phrase reference";
}

func simpleMarkup(start as string, raw as list of string) {
    match ($start) {
        when "**" { return withChildren("strong", [textOf(unescapeChars($raw))]); }
        when "*" { return withChildren("emphasis", [textOf(unescapeChars($raw))]); }
    }
    def code as doctree.Node init mk("codespan");
    $code.text = strings.join($raw, "");
    return $code;
}

# scanInterpreted reads interpreted text or a phrase reference whose content
# starts at a (just past the opening backtick), for markup that started at i
# (the backtick itself, or the `:role:` before it). The closing backtick may be
# followed by a reference suffix (`_` / `__`) or, with no prefix role, by a
# suffix role (`:role:`).
func scanInterpreted(
    cs as list of string,
    i as int,
    a as int,
    role as string,
    line as int,
    dead as map of int to bool) {
    def n as int init len($cs);
    def kind as int init END_TICK;
    if ($role != "") {
        $kind = END_ROLE_TICK;
    }
    def walked as list of int init [];
    def j as int init $a + 1;
    if ($a < $n and $cs[$a] == "\\") {
        $j = $j + 1;
    }
    while ($j < $n) {
        def key as int init deadKey($kind, $n, $j);
        if (maps.has($dead, $key)) {
            break;
        }
        $walked[] = $key;
        if ($cs[$j] == "\\") {
            $j = $j + 2;
            continue;
        }
        if ($cs[$j] == "`") {
            def f as int init refSuffixEnd($cs, $j + 1);
            def g as int init $f;
            if ($f == $j + 1 and $role == "") {
                $g = roleSuffixEnd($cs, $f);
            }
            if (endAllowed($cs, $j, $g)) {
                return interpreted($cs, $i, $a, $j, $f, $g, $role, $line);
            }
        }
        $j = $j + 1;
    }
    return deadScan(
        $a,
        "Inline interpreted text or phrase reference start-string without end-string.",
        $walked);
}

# refSuffixEnd steps over a `_` or `__` reference suffix after a closing backtick.
func refSuffixEnd(cs as list of string, f as int) {
    def k as int init $f;
    if ($k < len($cs) and $cs[$k] == "_") {
        $k = $k + 1;
        if ($k < len($cs) and $cs[$k] == "_") {
            $k = $k + 1;
        }
    }
    return $k;
}

# window joins up to `width` characters from position p, for a regex that
# anchors there.
func window(cs as list of string, p as int, width as int) {
    def e as int init $p + $width;
    if ($e > len($cs)) {
        $e = len($cs);
    }
    return strings.join($cs[$p..$e], "");
}

# roleSuffixEnd steps over a suffix role (`:role:`) after a closing backtick at
# f - 1, or returns f when there is none.
func roleSuffixEnd(cs as list of string, f as int) {
    if ($f >= len($cs) or $cs[$f] != ":") {
        return $f;
    }
    def m as regex.Match init regex.find(ROLE_SUFFIX_RE, window($cs, $f, 70));
    if ($m.start != 0) {
        return $f;
    }
    return $f + len($m.text);
}

# interpreted builds the node for interpreted text whose content is cs[a..j],
# whose closing backtick is at j, whose reference suffix ends at f and whose
# suffix role (if any) ends at g.
func interpreted(
    cs as list of string,
    i as int,
    a as int,
    j as int,
    f as int,
    g as int,
    role as string,
    line as int) {
    def raw as list of string init $cs[$a..$j];
    def suffix as string init strings.join($cs[$j + 1..$f], "");
    if ($suffix == "") {
        def r as string init $role;
        if ($g > $f) {
            # A suffix role, `text`:role:.
            $r = strings.join($cs[$f + 1..$g - 1], "");
        }
        def rn as InlineScan init roleNode($r, $raw);
        $rn.next = $g;
        return $rn;
    }
    if ($role != "") {
        return badScan(
            $g,
            "error",
            "Mismatch: both interpreted text role prefix and reference suffix.");
    }
    def raws as string init strings.join($cs[$i..$f], "");
    return gotScan(phraseRef(strings.join($raw, ""), $suffix, $raws, $line), $f);
}

# phraseRef builds a phrase reference: `text`_, `text <uri>`_ (an embedded URI),
# or `text <name_>`_ (an embedded alias).
func phraseRef(content as string, suffix as string, raw as string, line as int) {
    def text as string init $content;
    def target as string init "";
    if (strings.endsWith($content, ">")) {
        def lt as int init strings.lastIndexOf($content, "<");
        if ($lt == 0 or ($lt > 0 and $content[$lt - 1..$lt] == " ")) {
            $text = strings.trim($content[..$lt]);
            $target = regex.replace('\s+', $content[$lt + 1..len($content) - 1], "");
        }
    }
    def label as string init unescapeText($text);
    def lang as string init refLang("named", $suffix);
    def name as string init normName($label);
    def uri as string init "";
    def alias as string init "";
    if ($target != "" and strings.endsWith($target, "_") and not strings.endsWith($target, "\\_")) {
        $lang = "alias";
        $name = normName(stripTicks($target[..len($target) - 1]));
        if ($label == "") {
            $label = $name;
        } elseif ($suffix != "__") {
            # `text <name_>`_ also names the target "text".
            $alias = normName($label);
        }
    } elseif ($target != "") {
        $lang = refLang("embedded", $suffix);
        $uri = unescapeText($target);
        if ($label == "") {
            $label = $uri;
        }
        $name = normName($label);
    }
    def r as doctree.Node init refNode($lang, $name, $uri, [textOf($label)], $raw);
    $r.title = $alias;
    $r.level = $line;
    return $r;
}

# refLang is the reference kind for a base kind and its suffix: `__` makes a
# named reference anonymous and keeps an embedded URI from defining a target.
func refLang(base as string, suffix as string) {
    if ($suffix != "__") {
        return $base;
    }
    if ($base == "named") {
        return "anon";
    }
    return "embedded_anon";
}

# roleNode applies an interpreted text role to its content.
func roleNode(role as string, raw as list of string) {
    def content as string init unescapeChars($raw);
    match (strings.lower($role)) {
        when "", "title-reference", "title", "t" {
            return gotScan(withChildren("cite", [textOf($content)]), 0);
        }
        when "emphasis" { return gotScan(withChildren("emphasis", [textOf($content)]), 0); }
        when "strong" { return gotScan(withChildren("strong", [textOf($content)]), 0); }
        when "literal", "code" { return gotScan(codeOf($content), 0); }
        when "math" {
            # TeX as written: its backslashes are TeX's, not escapes (docutils
            # restores them for this role too).
            def mth as doctree.Node init mk("math_inline");
            $mth.text = strings.join($raw, "");
            return gotScan($mth, 0);
        }
        when "subscript", "sub" {
            def sub as doctree.Node init withChildren("subscript", [textOf($content)]);
            return gotScan($sub, 0);
        }
        when "superscript", "sup" {
            return gotScan(withChildren("superscript", [textOf($content)]), 0);
        }
        when "abbreviation", "ab", "abbr", "acronym", "ac" { return gotScan(abbrOf($content), 0); }
        when "pep-reference", "pep" { return numberedLink("PEP", $content); }
        when "rfc-reference", "rfc" { return numberedLink("RFC", $content); }
    }
    return badScan(0, "error", "Unknown interpreted text role \"" + $role + "\".");
}

func codeOf(text as string) {
    def code as doctree.Node init mk("codespan");
    $code.text = $text;
    return $code;
}

# abbrOf builds an abbreviation; a trailing "(expansion)" becomes its title, the
# way Sphinx's :abbr: role reads it.
func abbrOf(content as string) {
    def m as regex.Match init regex.find('^(.*\S)\s*\((.+)\)$', $content);
    if ($m.start == 0) {
        def a as doctree.Node init withChildren("abbr", [textOf($m.groups[0])]);
        $a.title = $m.groups[1];
        return $a;
    }
    return withChildren("abbr", [textOf($content)]);
}

# numberedLink is the :pep: / :rfc: role: a link to the numbered document.
func numberedLink(kind as string, content as string) {
    def problem as string init numberedProblem($kind, $content);
    if ($problem != "") {
        return badScan(0, "error", $problem);
    }
    return gotScan(numberedTarget($kind, $content), 0);
}

# numberedProblem is why content is not a valid :pep: / :rfc: reference, in
# docutils' words, or "" when it is. A PEP is 0 to 9999; an RFC is 1 to 99999
# (docutils has no upper bound) and may name a section after a `#`
# (`2822#section-3`), which must be non-empty and hold no whitespace.
func numberedProblem(kind as string, content as string) {
    if ($kind == "PEP") {
        if (not regex.matches('^[0-9]{1,4}$', $content)) {
            return "PEP number must be a number from 0 to 9999; \"" + $content + "\" is invalid.";
        }
        return "";
    }
    def m as regex.Match init regex.find('^([0-9]{1,5})(#\S+)?$', $content);
    if ($m.start < 0 or convert.toInt($m.groups[0]) < 1) {
        return "RFC number must be a number from 1 to 99999; \"" + $content + "\" is invalid.";
    }
    return "";
}

# numberedTarget is the link a valid :pep: / :rfc: reference makes: the text
# "PEP 8" / "RFC 2822", an RFC's section kept as the URL's fragment.
func numberedTarget(kind as string, content as string) {
    if ($kind == "PEP") {
        def pep as int init convert.toInt($content);
        def digits as string init "{$pep}";
        def padded as string init $digits;
        if (len($digits) < 4) {
            $padded = strings.replicate("0", 4 - len($digits)) + $digits;
        }
        return linkNode("https://peps.python.org/pep-" + $padded + "/", [textOf("PEP {$pep}")]);
    }
    def hash as int init strings.indexOf($content, "#");
    def section as string init "";
    def numText as string init $content;
    if ($hash >= 0) {
        $section = $content[$hash..];
        $numText = $content[..$hash];
    }
    def num as int init convert.toInt($numText);
    return linkNode(
        "https://datatracker.ietf.org/doc/html/rfc{$num}" + $section,
        [textOf("RFC {$num}")]);
}

# scanNameRef reads a `name_` / `name__` reference whose underscore is at p;
# `i` is where the current plain run starts (the name cannot reach before it).
func scanNameRef(cs as list of string, p as int, i as int, line as int) {
    def n as int init len($cs);
    def f as int init $p + 1;
    if ($f < $n and $cs[$f] == "_") {
        $f = $f + 1;
    }
    if (($f < $n and $cs[$f] == "_") or not followAllowed($cs, $f) or $p == $i) {
        return noScan($p + 1);
    }
    # The name is looked for in a short tail of the run, doubled while the name
    # may start before it, so a long run is not read again at every `_`.
    def width as int init 32;
    def from as int init $p;
    def m as regex.Match;
    while ($from > $i and $m.start <= 1) {
        $from = $p - $width;
        if ($from < $i) {
            $from = $i;
        }
        $m = regex.find(REFNAME_TAIL_RE, strings.join($cs[$from..$p], ""));
        if ($m.start < 0) {
            return noScan($p + 1);
        }
        $width = $width * 2;
    }
    def q as int init $from + $m.start;
    if ($q > 0 and not linkMayStart($cs[$q - 1])) {
        return noScan($p + 1);
    }
    def suffix as string init strings.join($cs[$p..$f], "");
    def lang as string init refLang("named", $suffix);
    def r as doctree.Node init refNode(
        $lang,
        normName($m.text),
        "",
        [textOf($m.text)],
        $m.text + $suffix);
    $r.level = $line;
    def sc as InlineScan init gotScan($r, $f);
    $sc.from = $q;
    return $sc;
}

# scanInlineTarget reads an inline target, _`text`, at p.
func scanInlineTarget(cs as list of string, p as int, line as int, dead as map of int to bool) {
    if (not startAllowed($cs, $p, 2)) {
        return noScan($p + 1);
    }
    def n as int init len($cs);
    def walked as list of int init [];
    def j as int init $p + 3;
    if ($cs[$p + 2] == "\\") {
        $j = $j + 1;
    }
    while ($j < $n) {
        def key as int init deadKey(END_TARGET, $n, $j);
        if (maps.has($dead, $key)) {
            break;
        }
        $walked[] = $key;
        if ($cs[$j] == "\\") {
            $j = $j + 2;
            continue;
        }
        if ($cs[$j] == "`" and endAllowed($cs, $j, $j + 1)) {
            def t as doctree.Node init mk("rst_itarget");
            $t.text = unescapeChars($cs[$p + 2..$j]);
            $t.level = $line;
            return gotScan($t, $j + 1);
        }
        $j = $j + 1;
    }
    return deadScan($p + 1, "Inline target start-string without end-string.", $walked);
}

# scanNoteRef reads a footnote or citation reference, `[label]_`, at p.
func scanNoteRef(cs as list of string, p as int, line as int) {
    def n as int init len($cs);
    if (not startAllowed($cs, $p, 1)) {
        return noScan($p + 1);
    }
    def k as int init $p + 1;
    while ($k < $n and $k - $p <= 100 and $cs[$k] != "]" and $cs[$k] != " ") {
        $k = $k + 1;
    }
    if ($k + 1 >= $n or $cs[$k] != "]" or $cs[$k + 1] != "_" or not followAllowed($cs, $k + 2)) {
        return noScan($p + 1);
    }
    def label as string init strings.join($cs[$p + 1..$k], "");
    if (not regex.matches(NOTE_LABEL_RE, $label)) {
        return noScan($p + 1);
    }
    def lang as string init "citation";
    if (regex.matches('^([0-9]+|#.*|\*)$', $label)) {
        $lang = "footnote";
    }
    def r as doctree.Node init refNode($lang, $label, "", [], "[" + $label + "]_");
    $r.level = $line;
    return gotScan($r, $k + 2);
}

# scanSubstRef reads a substitution reference, `|name|` (optionally `|name|_` or
# `|name|__`), at p.
func scanSubstRef(cs as list of string, p as int, line as int) {
    def n as int init len($cs);
    if (not startAllowed($cs, $p, 1)) {
        return noScan($p + 1);
    }
    def k as int init $p + 2;
    while ($k < $n and $cs[$k] != "|") {
        $k = $k + 1;
    }
    if ($k >= $n or $cs[$k - 1] == " ") {
        return noScan($p + 1);
    }
    def f as int init refSuffixEnd($cs, $k + 1);
    if (not followAllowed($cs, $f)) {
        return noScan($p + 1);
    }
    def name as string init regex.replace('\s+', unescapeChars($cs[$p + 1..$k]), " ");
    def raw as string init strings.join($cs[$p..$f], "");
    def r as doctree.Node init refNode("subst", $name, "", [], $raw);
    $r.level = $line;
    $r.attrs["suffix"] = strings.join($cs[$k + 1..$f], "");
    return gotScan($r, $f);
}

# scanRolePrefix reads `:role:` followed by interpreted text, at p.
func scanRolePrefix(cs as list of string, p as int, line as int, dead as map of int to bool) {
    if ($p + 1 >= len($cs) or not regex.matches('^[A-Za-z0-9]$', $cs[$p + 1])) {
        return noScan($p + 1);
    }
    def m as regex.Match init regex.find(ROLE_PREFIX_RE, window($cs, $p, 70));
    if ($m.start != 0 or not startAllowed($cs, $p, len($m.text))) {
        return noScan($p + 1);
    }
    return scanInterpreted($cs, $p, $p + len($m.text), $m.groups[0], $line, $dead);
}

# unescapeChars joins markup content with its backslash escapes applied: an
# escaped character stands for itself, an escaped space disappears.
func unescapeChars(raw as list of string) {
    def out as list of string init [];
    def k as int init 0;
    while ($k < len($raw)) {
        if ($raw[$k] == "\\" and $k + 1 < len($raw)) {
            if ($raw[$k + 1] != " ") {
                $out[] = $raw[$k + 1];
            }
            $k = $k + 2;
            continue;
        }
        $out[] = $raw[$k];
        $k = $k + 1;
    }
    return strings.join($out, "");
}

# stripTicks drops the backticks around a quoted reference name.
func stripTicks(s as string) {
    return regex.replace('^`+|`+$', $s, "");
}

func unescapeText(s as string) {
    if (not strings.contains($s, "\\")) {
        return $s;
    }
    return unescapeChars(strings.chars($s));
}
