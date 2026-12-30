# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# A MyST reader: its line pre-pass and directive dispatcher legitimately run
# past the L201 statement-count limit. Every other lint check stays active.
# lint-disable-file: L201

/**
 * A MyST (Markedly Structured Text) reader. MyST is CommonMark plus the
 * directives and roles of reStructuredText, as Sphinx and Jupyter Book write it.
 * `parse` turns MyST source into a `doctree` document tree (`doctree.Node`), the
 * tree `markdown.parse` and `rst.parse` build, so the same renderers serve it:
 * `toHtml` / `toXhtml` / `toAnsi` here, and `doctree.render` /
 * `doctree.renderPdf` / `doctree.findAll` on the tree.
 *
 * Everything `markdown` reads (CommonMark, GFM tables, task lists,
 * strikethrough, footnotes, ...) plus: directives in backtick fences
 * (```` ```{note} ````) or colon fences (`:::{note}`), with `:option:` lines or a
 * `---` options block; roles (``{sub}`2` ``); targets (`(label)=`) and
 * references to them (``{ref}`label` ``, ``{ref}`text <label>` ``, `{numref}`,
 * `{eq}`, `{doc}`); `%` comments; `+++` block breaks; front matter; and dollar
 * math (`$x$`, `$$ ... $$`). Directives: the admonitions, `code` /
 * `code-block`, `math`, `image`, `figure`, `topic`, `sidebar`, `rubric`,
 * `epigraph`, `container`, `raw`, `table`, `list-table`, `csv-table`,
 * `contents` and `eval-rst` (rST content, read by the `rst` module).
 *
 * Parsing is lenient: an unknown directive is kept as a literal block, an
 * unknown role as text, and `check` reports both as `Diagnostic`s;
 * `Options{strict: true}` turns the first problem into a catchable `"myst"`
 * error. There is no file I/O: `include` and `:file:` options are refused.
 * @module myst
 * @note Write MyST in raw `'...'` strings: cooked ones interpolate `{...}`.
 * @example
 * use io;
 * import "myst.j" as myst;
 * io.printf("%s\n", myst.toHtml('```{note}
 * Mind the *gap*.
 * ```
 *
 * H{sub}`2`O'));
 */
import "./doctree.j" as doctree;
import "./markdown.j" as markdown;
import "./rst.j" as rst;
import "./csv.j" as csv;
use strings;
use regex;
use convert;
use lists;
use maps;
use kv;
use channel;
use math;

/**
 * Options for `parse` and `toHtml`. The zero value is what they do without it.
 * @field strict {bool} throw the first warning or error as a `"myst"` error
 *   instead of recovering from it
 * @field allowRawHtml {bool} pass raw HTML through when rendering (trusted
 *   input only); escaped by default
 * @field noDollarMath {bool} read `$...$` and `$$...$$` as plain text rather
 *   than math
 * @field noColonFence {bool} read `:::` lines as plain text rather than
 *   directive fences
 */
export def struct Options {
    strict as bool,
    allowRawHtml as bool,
    noDollarMath as bool,
    noColonFence as bool
};

/**
 * One problem found in a document.
 * @field severity {string} `"warning"` (recovered from, likely unintended) or
 *   `"error"` (markup that could not be read as written)
 * @field line {int} the 1-based source line it was found on; 0 when not known
 * @field message {string} what went wrong
 */
export def struct Diagnostic {
    severity as string,
    line as int,
    message as string
};

# Directive nesting deeper than this is a kind "limit" error.
def const MAX_DEPTH as int init 50;
# A csv-table with more cells than this (after short rows are padded to the
# widest) is a kind "limit" error, as in the rst module.
def const MAX_TABLE_CELLS as int init 20000;
# A source over this many characters is a kind "limit" error, checked before
# anything is parsed (as in the markdown and rst modules).
def const MAX_SOURCE as int init 2097152;
# The most characters the contents of all directives may add up to. Content is
# parsed again at each level it is nested in (an unclosed fence takes the rest
# of the source), so the source cap alone does not bound the work.
def const MAX_CONTENT as int init 4194304;
# The most nodes a whole document may have, its directives' content included
# (markdown's own cap for one parse). A link's URL and title, and text copied
# from a target, count a node for each COPY_CHARS characters.
def const MAX_NODES as int init 100000;
def const COPY_CHARS as int init 64;
# The attribute holding a node's label until references are resolved: a name no
# attribute list can spell (a reader turns U+0000 into U+FFFD).
def const LABEL_KEY as string init "\u0000label";
def const ROLE_RE as string init '\{([A-Za-z][A-Za-z0-9_:+.-]*)\}$';
def const TARGET_RE as string init '^\(([^()\s][^()]*)\)=(?:\s+|$)';
def const FENCE_RE as string init '^(`{3,}|~{3,})(.*)$';
def const LIST_ITEM_RE as string init '^([-+*]|[0-9]{1,9}[.)])( +|$)';
def const COLON_RE as string init '^(:{3,})\{([^}\s]+)\}(.*)$';

# HTML whose text runs to a closer of its own (CommonMark's HTML blocks 1 to
# 5): what opens it, and the closer.
def const RAW_HTML as list of list of string init [
    ['^<(?i:script|pre|style|textarea)(?:[\s>]|$)', '(?i)</(?:script|pre|style|textarea)>'],
    ['^<!--', '-->'],
    ['^<\?', '\?>'],
    ['^<![A-Za-z]', '>'],
    ['^<!\[CDATA\[', '\]\]>']
];

# What one run threads through the lowering: the options, the source lines (to
# find the line of a role), and `state`, a store shared by every copy: "nodes"
# made so far, "content" the characters parsed as directive content, where the
# role search stands (see roleLine), "notes" the directives with footnotes, and
# the labels met (see relabeled).
def struct Ctx {
    opts as Options,
    lines as list of string,
    state as kv.Store
};

# The parsed document and the problems found on the way.
def struct Result {
    doc as doctree.Node,
    diags as list of Diagnostic
};

include "./myst_directives.inc.j";

func mystFail(msg as string) {
    throw Error{kind: "myst", message: $msg};
}

func mk(kind as string) {
    def n as doctree.Node;
    $n.kind = $kind;
    return $n;
}

func textOf(s as string) {
    def n as doctree.Node init mk("text");
    $n.text = $s;
    return $n;
}

func withChildren(kind as string, kids as list of doctree.Node) {
    def n as doctree.Node init mk($kind);
    $n.children = $kids;
    return $n;
}

# diagNode is a problem kept in the tree where it was found and lifted out by
# `run`: the severity rides in `lang`, the line in `level`.
func diagNode(severity as string, line as int, message as string) {
    def n as doctree.Node init mk("myst_diag");
    $n.lang = $severity;
    $n.level = $line;
    $n.text = $message;
    return $n;
}

# --- the node budget ---------------------------------------------------

func tooManyNodes() {
    throw Error{kind: "limit", message: "myst: document too large (over {MAX_NODES} nodes)"};
}

# charge counts `n` nodes against the document's budget.
func charge(ctx as Ctx, n as int) {
    if (kv.incr($ctx.state, "nodes", $n) > MAX_NODES) {
        tooManyNodes();
    }
    return;
}

# chargeCopy counts text copied from a target.
func chargeCopy(ctx as Ctx, s as string) {
    def n as int init len($s) // COPY_CHARS;
    if ($n > 0) {
        charge($ctx, $n);
    }
    return;
}

# nodeCost is what a subtree counts.
func nodeCost(n as doctree.Node) as int {
    def total as int init 1;
    if ($n.url != "" or $n.title != "") {
        $total = $total + (len($n.url) + len($n.title)) // COPY_CHARS;
    }
    for (def c in $n.children) {
        $total = $total + nodeCost($c);
    }
    return $total;
}

# parseMarkdown is markdown.parse within what is left of the budget.
func parseMarkdown(src as string, math as bool, ctx as Ctx) as doctree.Node {
    def left as int init MAX_NODES - convert.toInt(kv.get($ctx.state, "nodes"));
    if ($left <= 0) {
        tooManyNodes();
    }
    def doc as doctree.Node init markdown.parse(
        $src,
        markdown.ParseOptions{math: $math, frontMatter: false, inlineMath: true, maxNodes: $left});
    charge($ctx, nodeCost($doc) - 1);
    return $doc;
}

# --- the line of a role ----------------------------------------------

# roleLine is the source line of the next `{name}` role in the block starting
# at `line`. Roles are met in source order, so the search goes on from the one
# before in the same block; one it cannot find (its name written with an
# escape) has the block's line, as has every role after it there.
func roleLine(ctx as Ctx, line as int, name as string) as int {
    if ($line <= 0 or $line > len($ctx.lines)) {
        return $line;
    }
    def st as kv.Store init $ctx.state;
    def at as int init $line;
    def col as int init 0;
    if (kv.get($st, "block") == "{$line}") {
        $at = convert.toInt(kv.get($st, "line"));
        $col = convert.toInt(kv.get($st, "col"));
    }
    kv.set($st, "block", "{$line}", 0);
    while ($at > 0 and $at <= len($ctx.lines)) {
        def k as int init strings.indexOf($ctx.lines[$at - 1], '{' + $name + '}`', $col);
        if ($k >= 0) {
            kv.set($st, "line", "{$at}", 0);
            kv.set($st, "col", "{$k + len($name) + 3}", 0);
            return $at;
        }
        if (strings.trim($ctx.lines[$at - 1]) == "") {
            break;
        }
        $at = $at + 1;
        $col = 0;
    }
    kv.set($st, "line", "0", 0);
    kv.set($st, "col", "0", 0);
    return $line;
}

# --- the line pre-pass -----------------------------------------------

# frontMatterEnd is the index of the line closing a front-matter block that
# opens the document (`---` ... `---` or `...`), or -1.
func frontMatterEnd(lines as list of string) {
    if (len($lines) == 0 or strings.trimRight($lines[0]) != "---") {
        return -1;
    }
    for (def k in 1..len($lines)) {
        def t as string init strings.trimRight($lines[$k]);
        if ($t == "---" or $t == "...") {
            return $k;
        }
    }
    return -1;
}

func longestTickRun(lines as list of string) {
    def most as int init 0;
    for (def l in $lines) {
        def m as regex.Match init regex.find('^\s*(`+)', $l);
        if ($m.start == 0 and len($m.groups[0]) > $most) {
            $most = len($m.groups[0]);
        }
    }
    return $most;
}

# tickWrap writes text as a code span, with a backtick fence longer than any
# run inside it.
func tickWrap(s as string) {
    def most as int init 0;
    for (def m in regex.findAll('`+', $s)) {
        if (len($m.text) > $most) {
            $most = len($m.text);
        }
    }
    def fence as string init strings.replicate("`", $most + 1);
    if (strings.startsWith($s, "`") or strings.endsWith($s, "`")) {
        return $fence + " " + $s + " " + $fence;
    }
    return $fence + $s + $fence;
}

# isFenceRun reports whether a line is only a run of at least `least` `ch`
# characters, the closer of a fence (counted here: a regex repeat count is
# capped at 1000).
func isFenceRun(line as string, ch as string, least as int) {
    def t as string init strings.trim($line);
    return len($t) >= $least and strings.replace($t, $ch, "") == "";
}

# unified is a source with every line ending a `\n`, and without a byte order
# mark.
func unified(src as string) as string {
    def s as string init $src;
    if (strings.startsWith($s, "\uFEFF")) {
        $s = $s[1..];
    }
    if (not strings.contains($s, "\r")) {
        return $s;
    }
    return strings.replace(strings.replace($s, "\r\n", "\n"), "\r", "\n");
}

func tooDeep() {
    return Error{
        kind: "limit",
        message: "myst: document nests too deep (over {MAX_DEPTH} directive levels)"
    };
}

# checkNesting throws when the admonitions in colon fences from line `from` on
# nest more than `room` levels: each level parses all the text inside it again, so
# finding out one level at a time costs as many parses. It counts only what is
# certain to nest and stops at anything else (another directive, an indented
# fence, code, HTML, math, an option block); `blocks` checks every level itself.
func checkNesting(lines as list of string, from as int, room as int) {
    # The colon counts of the open fences, the outermost first.
    def open as list of int init [];
    for (def k in $from..len($lines)) {
        def line as string init $lines[$k];
        if (regex.matches('^\s*(?:`{3}|~{3}|<|\$\$|---|\s+:{3,}\{)', $line)) {
            return;
        }
        if (not strings.contains($line, ":::")) {
            continue;
        }
        def m as regex.Match init regex.find(COLON_RE, $line);
        if ($m.start == 0) {
            if (not lists.contains(ADMONITIONS, $m.groups[1])) {
                return;
            }
            $open[] = len($m.groups[0]);
            if (len($open) > $room) {
                throw tooDeep();
            }
            continue;
        }
        # A closer ends the outermost fence it is long enough for, and with it
        # every fence inside.
        for (def at in 0..len($open)) {
            if (isFenceRun($line, ":", $open[$at])) {
                $open = $open[..$at];
                break;
            }
        }
    }
}

# preprocess rewrites the MyST syntax markdown does not read into syntax it
# does: colon fences into backtick fences, `$$` blocks into `{math}` fences; it
# drops `%` comments and the front matter, and makes a `+++` a
# thematic break. `base` is the line number of the first line. Fenced code and
# raw HTML stay as written. Front matter opens the document only (`depth` 0).
func preprocess(src as string, base as int, opts as Options, depth as int) {
    def lines as list of string init strings.split($src, "\n");
    def out as list of string init [];
    def n as int init len($lines);
    def i as int init 0;
    if ($depth == 0) {
        def fm as int init frontMatterEnd($lines);
        if ($fm > 0) {
            for (def k in 0..$fm + 1) {
                $out[] = "";
            }
            $i = $fm + 1;
        }
    }
    def fenceCh as string init "";
    def fenceLen as int init 0;
    # The closer of the raw HTML being read, "" outside any.
    def rawEnd as string init "";
    # Set once a `$$` block found no closer: no later one has any.
    def mathOpen as bool init false;
    # Set once the nesting from the first colon fence on was checked.
    def nestingChecked as bool init false;
    def listCols as list of int init [];
    def starts as list of int init [];
    def srcs as list of int init [];
    while ($i < $n) {
        # Where source line i's output starts, for the line map.
        $starts[] = len($out);
        $srcs[] = $base + $i;
        def line as string init $lines[$i];
        def t as string init strings.trimLeft($line);
        def ind as string init $line[..len($line) - len($t)];
        if ($fenceCh != "") {
            $out[] = $line;
            if (isFenceRun($t, $fenceCh, $fenceLen)) {
                $fenceCh = "";
            }
            $i = $i + 1;
            continue;
        }
        # Fences and list items are told apart by their indent relative to
        # the innermost list item's content column; a line indented four or
        # more past it is indented code (or paragraph text), never a fence.
        if ($t != "") {
            while (len($listCols) > 0 and len($ind) < $listCols[len($listCols) - 1]) {
                $listCols = $listCols[..len($listCols) - 1];
            }
        }
        def col as int init 0;
        if (len($listCols) > 0) {
            $col = $listCols[len($listCols) - 1];
        }
        def fenceable as bool init len($ind) - $col <= 3;
        if ($fenceable) {
            def lm as regex.Match init regex.find(LIST_ITEM_RE, $t);
            if ($lm.start == 0) {
                def gap as int init len($lm.groups[1]);
                if ($gap == 0 or $gap > 4) {
                    $gap = 1;
                }
                $listCols[] = len($ind) + len($lm.groups[0]) + $gap;
            }
        }
        if ($rawEnd != "" and $t != "" and len($ind) < $col) {
            # The list item the HTML is in has ended.
            $rawEnd = "";
        }
        if ($rawEnd == "" and $fenceable and strings.startsWith($t, "<")) {
            for (def rh in RAW_HTML) {
                if (regex.matches($rh[0], $t)) {
                    $rawEnd = $rh[1];
                }
            }
        }
        if ($rawEnd != "") {
            $out[] = $line;
            if (regex.matches($rawEnd, $t)) {
                $rawEnd = "";
            }
            $i = $i + 1;
            continue;
        }
        def fm2 as regex.Match init regex.find(FENCE_RE, $t);
        if ($fenceable and $fm2.start == 0 and
            not ($fm2.groups[0][..1] == "`" and strings.contains($fm2.groups[1], "`"))) {
            $fenceCh = $fm2.groups[0][..1];
            $fenceLen = len($fm2.groups[0]);
            $out[] = $line;
            $i = $i + 1;
            continue;
        }
        def cm as regex.Match init regex.find(COLON_RE, $t);
        if ($fenceable and $cm.start == 0 and not $opts.noColonFence) {
            if (not $nestingChecked) {
                checkNesting($lines, $i, MAX_DEPTH - $depth);
                $nestingChecked = true;
            }
            def want as int init len($cm.groups[0]);
            def j as int init $i + 1;
            while ($j < $n and not isFenceRun($lines[$j], ":", $want)) {
                $j = $j + 1;
            }
            def body as list of string init $lines[$i + 1..$j];
            def ticks as string init strings.replicate("`", math.max(3, longestTickRun($body) + 1));
            $out[] = $ind + $ticks + '{' + $cm.groups[1] + '}' + $cm.groups[2];
            for (def b in $body) {
                $out[] = $b;
            }
            $out[] = $ind + $ticks;
            $i = $j + 1;
            continue;
        }
        if (len($ind) <= 3 and
            ($t == "%" or strings.startsWith($t, "% ") or strings.startsWith($t, "%"))) {
            $i = $i + 1;
            continue;
        }
        if (len($ind) <= 3 and regex.matches('^\+\+\+(?:\s.*)?$', $t)) {
            $out[] = $ind + "***";
            $i = $i + 1;
            continue;
        }
        if (not $opts.noDollarMath and len($ind) <= 3 and strings.startsWith($t, "$$")) {
            def single as regex.Match init regex.find('^\$\$(.+?)\$\$\s*(?:\(([^()]+)\))?\s*$', $t);
            def mathLines as list of string init [];
            def label as string init "";
            def next as int init $i + 1;
            if ($single.start == 0) {
                $mathLines = [$single.groups[0]];
                $label = $single.groups[1];
            } else {
                def first as string init strings.trim($t[2..]);
                if ($first != "") {
                    $mathLines[] = $first;
                }
                def j as int init $i + 1;
                def closed as bool init false;
                while ($j < $n and not $mathOpen) {
                    def tj as string init strings.trim($lines[$j]);
                    def endm as regex.Match init regex.find('^(.*?)\$\$\s*(?:\(([^()]+)\))?$', $tj);
                    if ($endm.start == 0) {
                        if ($endm.groups[0] != "") {
                            $mathLines[] = $endm.groups[0];
                        }
                        $label = $endm.groups[1];
                        $closed = true;
                        break;
                    }
                    $mathLines[] = $lines[$j];
                    $j = $j + 1;
                }
                if (not $closed) {
                    $mathOpen = true;
                    $out[] = $line;
                    $i = $i + 1;
                    continue;
                }
                $next = $j + 1;
            }
            $out[] = $ind + '```{math}';
            if ($label != "") {
                $out[] = $ind + ":label: " + $label;
                $out[] = "";
            }
            for (def ml in $mathLines) {
                $out[] = $ind + $ml;
            }
            $out[] = $ind + "```";
            $i = $next;
            continue;
        }
        $out[] = $line;
        $i = $i + 1;
    }
    return Pre{text: strings.join($out, "\n"), base: $base, starts: $starts, srcs: $srcs};
}

# The markdown text preprocess writes and its line map: output line
# `starts[k]` (0-based) is the first written for source line `srcs[k]`; a line
# before the first start (front matter) is `base` plus its index.
def struct Pre {
    text as string,
    base as int,
    starts as list of int,
    srcs as list of int
};

# srcLine is the source line of output line `line` (1-based): the line its
# source line's output starts on, plus how far into that output it is, but
# not past the next source line written.
func srcLine(pre as Pre, line as int) as int {
    def o as int init $line - 1;
    def lo as int init 0;
    def hi as int init len($pre.starts);
    while ($lo < $hi) {
        def mid as int init ($lo + $hi) // 2;
        if ($pre.starts[$mid] <= $o) {
            $lo = $mid + 1;
        } else {
            $hi = $mid;
        }
    }
    if ($lo == 0) {
        return $pre.base + $o;
    }
    def k as int init $lo - 1;
    def at as int init $pre.srcs[$k] + $o - $pre.starts[$k];
    if ($k + 1 < len($pre.srcs) and $at >= $pre.srcs[$k + 1]) {
        return $pre.srcs[$k + 1] - 1;
    }
    return $at;
}

# lineMapped reports whether the map moves any line: a rewrite that wrote
# more or fewer lines than it read, or a dropped comment line.
func lineMapped(pre as Pre) as bool {
    for (def k in 0..len($pre.starts)) {
        if ($pre.srcs[$k] - $pre.base != $pre.starts[$k]) {
            return true;
        }
    }
    return false;
}

# remapped is `n` with each position's line, a line of the markdown text
# preprocess wrote, turned into its source line.
func remapped(n as doctree.Node, pre as Pre) as doctree.Node {
    if (len($n.children) == 0) {
        if ($n.line > 0) {
            $n.line = srcLine($pre, $n.line);
        }
        return $n;
    }
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        $kids[] = remapped($c, $pre);
    }
    def out as doctree.Node init rebuilt($n, $n.attrs, $kids);
    if ($out.line > 0) {
        $out.line = srcLine($pre, $out.line);
    }
    return $out;
}

# shifted is `n` with every position moved `lines` down and `cols` right:
# content parsed on its own (a directive's body, eval-rst) placed where it
# sits in the source. A position not set stays unset.
func shifted(n as doctree.Node, lines as int, cols as int) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        $kids[] = shifted($c, $lines, $cols);
    }
    def out as doctree.Node init rebuilt($n, $n.attrs, $kids);
    if ($out.line > 0) {
        $out.line = $out.line + $lines;
    }
    if ($out.col > 0) {
        $out.col = $out.col + $cols;
    }
    return $out;
}

# --- lowering the markdown tree ---------------------------------------

func isBlockNode(n as doctree.Node) {
    return lists.contains(
        [
            "paragraph",
            "heading",
            "code",
            "list",
            "item",
            "quote",
            "admonition",
            "definition_list",
            "def_term",
            "def_desc",
            "table",
            "row",
            "cell",
            "thematic_break",
            "html_block",
            "page_break",
            "footnote",
            "topic",
            "figure",
            "caption",
            "legend",
            "rubric",
            "container",
            "line_block",
            "math",
            "toc",
            "myst_contents"
        ],
        $n.kind);
}

# targetOf reads a `(label)=` target off the start of a paragraph: the label,
# and whether anything follows it in the paragraph.
def struct TargetScan {
    label as string,
    rest as bool
};

func targetOf(p as doctree.Node) {
    def none as TargetScan init TargetScan{label: "", rest: false};
    if ($p.kind != "paragraph" or len($p.children) == 0 or $p.children[0].kind != "text") {
        return $none;
    }
    def m as regex.Match init regex.find(TARGET_RE, $p.children[0].text);
    if ($m.start != 0) {
        return $none;
    }
    return TargetScan{
        label: strings.trim($m.groups[0]),
        rest: len($p.children) > 1 or $m.end < len($p.children[0].text)
    };
}

func dropTarget(p as doctree.Node) {
    def out as doctree.Node init $p;
    def m as regex.Match init regex.find(TARGET_RE, $out.children[0].text);
    $out.children[0].text = $out.children[0].text[$m.end..];
    if ($out.children[0].text == "") {
        $out.children = $out.children[1..];
    }
    return $out;
}

# labelNode marks a node as the target of a label: its id (the label itself
# when it is a valid id, else a slug of it) and the label for references.
func labelNode(n as doctree.Node, label as string) {
    def id as string init $label;
    if (not regex.matches('^[A-Za-z][A-Za-z0-9_:.-]*$', $id)) {
        $id = slugOf($label);
    }
    $n.attrs["id"] = $id;
    $n.attrs[LABEL_KEY] = $label;
    return $n;
}

# lowerKids lowers a list of children: blocks one by one (directives built,
# targets attached), runs of inline nodes through the role pass. `line` is the
# line of the node they are in.
func lowerKids(kids as list of doctree.Node, ctx as Ctx, depth as int, line as int) {
    def out as list of doctree.Node init [];
    def pending as string init "";
    def pendingLine as int init 0;
    def inl as list of doctree.Node init [];
    for (def k in $kids) {
        if (not isBlockNode($k)) {
            $inl[] = $k;
            continue;
        }
        if (len($inl) > 0) {
            for (def x in lowerInline($inl, $ctx, $line)) {
                $out[] = $x;
            }
            $inl = [];
        }
        def node as doctree.Node init $k;
        def ts as TargetScan init targetOf($node);
        if ($ts.label != "") {
            if (not $ts.rest) {
                $pending = $ts.label;
                $pendingLine = $node.line;
                continue;
            }
            $node = labelNode(dropTarget($node), $ts.label);
        }
        def built as list of doctree.Node init [];
        if ($node.kind == "code" and regex.matches('^\{[^}]+\}$', $node.lang)) {
            $built = placedDirective(directiveNodes($node, $ctx, $depth), $node.line, $node.col);
        } else {
            $built = [lowerNode($node, $ctx, $depth, $line)];
        }
        for (def b in $built) {
            if ($pending != "" and $b.kind != "myst_diag") {
                $out[] = labelNode($b, $pending);
                $pending = "";
            } else {
                $out[] = $b;
            }
        }
    }
    if (len($inl) > 0) {
        for (def x in lowerInline($inl, $ctx, $line)) {
            $out[] = $x;
        }
    }
    if ($pending != "") {
        $out[] = diagNode(
            "warning",
            $pendingLine,
            "Target \"(" + $pending + ")=\" has nothing after it to label.");
    }
    return $out;
}

# placedDirective places the nodes a directive written at `line`, `col`
# built: its body was parsed on its own, dedented to the fence's column, so
# the body's positions move `col - 1` right; a node without a position (the
# directive's own) takes the fence's.
func placedDirective(built as list of doctree.Node, line as int, col as int) {
    def out as list of doctree.Node init [];
    for (def b in $built) {
        if ($b.kind == "myst_diag") {
            $out[] = $b;
            continue;
        }
        def n as doctree.Node init $b;
        if ($col > 1) {
            $n = shifted($b, 0, $col - 1);
        }
        if ($n.line == 0) {
            $n.line = $line;
            $n.col = $col;
        }
        $out[] = $n;
    }
    return $out;
}

func lowerNode(n as doctree.Node, ctx as Ctx, depth as int, line as int) {
    if (len($n.children) == 0) {
        return $n;
    }
    def at as int init $n.line;
    if ($at == 0) {
        $at = $line;
    }
    return rebuilt($n, $n.attrs, lowerKids($n.children, $ctx, $depth, $at));
}

# rebuilt is `n` with new attributes and children, built from n's fields: a
# copy of `n` would deep-copy the whole subtree only to drop its children.
func rebuilt(n as doctree.Node, attrs as map of string to string, kids as list of doctree.Node) {
    return doctree.Node{
        kind: $n.kind,
        level: $n.level,
        text: $n.text,
        lang: $n.lang,
        ordered: $n.ordered,
        url: $n.url,
        title: $n.title,
        align: $n.align,
        attrs: $attrs,
        children: $kids,
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
}

# lowerInline turns `{role}` + a code span into the role's node, recursing
# into inline containers (emphasis, links, ...). `line` is the block's line.
func lowerInline(ns as list of doctree.Node, ctx as Ctx, line as int) {
    def out as list of doctree.Node init [];
    def n as int init len($ns);
    def i as int init 0;
    while ($i < $n) {
        def c as doctree.Node init $ns[$i];
        if ($c.kind == "text" and $i + 1 < $n and $ns[$i + 1].kind == "codespan") {
            def m as regex.Match init regex.find(ROLE_RE, $c.text);
            if ($m.start >= 0) {
                if ($m.start > 0) {
                    $out[] = textOf($c.text[..$m.start]);
                }
                def name as string init $m.groups[0];
                def at as int init roleLine($ctx, $line, $name);
                for (def r in roleNodes($name, $ns[$i + 1].text, $at)) {
                    $out[] = $r;
                }
                $i = $i + 2;
                continue;
            }
        }
        if (len($c.children) > 0) {
            $c.children = lowerInline($c.children, $ctx, $line);
        }
        $out[] = $c;
        $i = $i + 1;
    }
    return $out;
}

# explicitTarget splits a role's content `text <target>` into its two parts
# (text "" when there is no explicit title).
def struct RoleTarget {
    text as string,
    target as string
};

func explicitTarget(s as string) {
    def m as regex.Match init regex.find('^(.*\S)\s*<([^<>]+)>$', strings.trim($s));
    if ($m.start == 0) {
        return RoleTarget{text: $m.groups[0], target: strings.trim($m.groups[1])};
    }
    return RoleTarget{text: "", target: strings.trim($s)};
}

func spanOf(kind as string, text as string) {
    return withChildren($kind, [textOf($text)]);
}

func classed(n as doctree.Node, cls as string) {
    $n.attrs["class"] = $cls;
    return $n;
}

# roleNodes is what a role on `line` becomes. Cross-references are placeholders
# (`myst_ref`) until every label in the document is known.
func roleNodes(name as string, content as string, line as int) {
    match ($name) {
        when "emphasis" { return [spanOf("emphasis", $content)]; }
        when "strong" { return [spanOf("strong", $content)]; }
        when "sub", "subscript" { return [spanOf("subscript", $content)]; }
        when "sup", "superscript" { return [spanOf("superscript", $content)]; }
        when "literal", "code", "samp", "file", "command" {
            def c as doctree.Node init mk("codespan");
            $c.text = $content;
            return [$c];
        }
        when "kbd" {
            def k as doctree.Node init mk("codespan");
            $k.text = $content;
            return [classed($k, "kbd")];
        }
        when "math" {
            def mth as doctree.Node init mk("math_inline");
            $mth.text = $content;
            return [$mth];
        }
        when "guilabel", "menuselection" { return [classed(spanOf("span", $content), $name)]; }
        when "abbr" {
            def a as doctree.Node init withChildren("abbr", [textOf($content)]);
            def am as regex.Match init regex.find('^(.*\S)\s*\(([^()]*)\)$', $content);
            if ($am.start == 0) {
                $a.children = [textOf($am.groups[0])];
                $a.title = $am.groups[1];
            }
            return [$a];
        }
        when "pep", "rfc" {
            # rST's roles, checked the way docutils checks them.
            try {
                return [rst.roleLink($name, $content)];
            } catch (e) {
                if ($e.kind != "rst") {
                    throw $e;
                }
                return [
                    diagNode("error", $line, $e.message),
                    textOf('{' + $name + '}' + tickWrap($content))
                ];
            }
        }
        when "ref", "numref", "eq", "doc", "download", "term" {
            def rt as RoleTarget init explicitTarget($content);
            def r as doctree.Node init mk("myst_ref");
            $r.lang = $name;
            $r.text = $rt.target;
            $r.title = $rt.text;
            $r.level = $line;
            return [$r];
        }
        else {
            return [
                diagNode("warning", $line, "Unknown role \"" + $name + "\"; kept as text."),
                textOf('{' + $name + '}' + tickWrap($content))
            ];
        }
    }
}

func slugOf(title as string) {
    def s as string init regex.replace('[^a-z0-9]+', strings.lower($title), "-");
    $s = regex.replace('^[^a-z]+', $s, "");
    $s = regex.replace('-+$', $s, "");
    if ($s == "") {
        return "section";
    }
    return $s;
}

# --- parsing a body of MyST --------------------------------------------

# blocks parses MyST source into block nodes, with diagnostics left in place
# as placeholders. `base` is the source line of the first line. Front matter
# opens the document only (`depth` 0), never a directive's content.
func blocks(src as string, base as int, ctx as Ctx, depth as int) {
    if ($depth > MAX_DEPTH) {
        throw tooDeep();
    }
    if ($depth > 0 and kv.incr($ctx.state, "content", len($src)) > MAX_CONTENT) {
        throw Error{
            kind: "limit",
            message: "myst: directives nest too much text (over {MAX_CONTENT} characters)"
        };
    }
    def pre as Pre init preprocess($src, $base, $ctx.opts, $depth);
    def doc as doctree.Node init parseMarkdown($pre.text, not $ctx.opts.noDollarMath, $ctx);
    if ($depth > 0 and strings.contains($src, "[^")) {
        def nth as int init kv.incr($ctx.state, "notes", 1);
        $doc = scopedNotes($doc, "fn-d{$nth}", "fnref-d{$nth}");
    }
    if (lineMapped($pre)) {
        $doc = remapped($doc, $pre);
    } elseif ($base != 1) {
        $doc = shifted($doc, $base - 1, 0);
    }
    return lowerKids($doc.children, $ctx, $depth, $base);
}

# scopedNotes gives the footnotes of a directive's content and the references to
# them ids of their own, `note` and `ref` in place of markdown's `fn` and
# `fnref`: each content is numbered from 1.
func scopedNotes(n as doctree.Node, note as string, ref as string) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "footnote_ref") {
            $c.url = "#" + $note + $c.url[len("#fn")..];
            $c.attrs["id"] = $ref + $c.attrs["id"][len("fnref")..];
        } elseif ($c.kind == "footnote") {
            $c.attrs["id"] = $note + $c.attrs["id"][len("fn")..];
            $c.attrs["backref"] = $ref + $c.attrs["backref"][len("fnref")..];
        }
        if (len($c.children) > 0) {
            $c = scopedNotes($c, $note, $ref);
        }
        $kids[] = $c;
    }
    return rebuilt($n, $n.attrs, $kids);
}

# --- references ------------------------------------------------------

# A label's target: its id and the text a reference shows by default.
def struct Target {
    id as string,
    title as string
};

# repeatsLabel reports whether two labels under `n` have the same name or
# give the same id; the ids go into `ctx.state`.
func repeatsLabel(n as doctree.Node, ctx as Ctx) as bool {
    for (def c in $n.children) {
        if (maps.has($c.attrs, LABEL_KEY) and
            (not kv.add($ctx.state, "id " + $c.attrs["id"], "", 0) or
            not kv.add($ctx.state, "name " + strings.lower($c.attrs[LABEL_KEY]), "", 0))) {
            return true;
        }
        if (len($c.children) > 0 and repeatsLabel($c, $ctx)) {
            return true;
        }
    }
    return false;
}

# relabeled is `n` with each label's id its own: one that an earlier label has
# gets the first free number from 2 on, and a warning. The first of two
# labels with the same name is the one references find.
func relabeled(n as doctree.Node, ctx as Ctx) as doctree.Node {
    def none as list of doctree.Node init [];
    def out as doctree.Node init rebuilt($n, $n.attrs, $none);
    for (def c in $n.children) {
        if (not maps.has($c.attrs, LABEL_KEY)) {
            $out.children[] = relabeled($c, $ctx);
            continue;
        }
        def label as string init $c.attrs[LABEL_KEY];
        def id as string init $c.attrs["id"];
        def free as string init $id;
        while (not kv.add($ctx.state, "taken " + $free, "", 0)) {
            def next as int init kv.incr($ctx.state, "next " + $id, 1) + 1;
            $free = "{$id}-{$next}";
        }
        if (not kv.add($ctx.state, "first " + strings.lower($label), "", 0)) {
            $out.children[] = diagNode(
                "warning",
                $c.line,
                "Duplicate target name: \"" + $label + "\".");
        } elseif ($free != $id) {
            $out.children[] = diagNode(
                "warning",
                $c.line,
                "Target \"" + $label + "\" has the id of an earlier one, \"" + $id +
                    "\"; it gets \"" + $free + "\".");
        }
        $out.children[] = relabeled($c, $ctx);
        $out.children[len($out.children) - 1].attrs["id"] = $free;
    }
    return $out;
}

func collectLabels(n as doctree.Node, into as map of string to Target) { # lint-disable: L205
    def out as map of string to Target init $into;
    for (def c in $n.children) {
        if (maps.has($c.attrs, LABEL_KEY)) {
            def key as string init strings.lower($c.attrs[LABEL_KEY]);
            if (not maps.has($out, $key)) {
                $out[$key] = Target{id: $c.attrs["id"], title: labelTitle($c)};
            }
        }
        if (len($c.children) > 0) {
            $out = collectLabels($c, $out);
        }
    }
    return $out;
}

# labelTitle is the text a reference to a node shows: a heading's text, a
# figure's caption, a table's title, else nothing (the label itself is used).
func labelTitle(n as doctree.Node) {
    if ($n.kind == "heading") {
        return doctree.text($n);
    }
    if ($n.kind == "table" and $n.title != "") {
        return $n.title;
    }
    if ($n.kind == "figure") {
        for (def c in $n.children) {
            if ($c.kind == "caption") {
                return doctree.text($c);
            }
        }
    }
    return "";
}

# resolveRefs replaces each myst_ref with a link to its target (or, for an
# unknown label, its text and a warning), and drops the bookkeeping attrs.
func resolveRefs(n as doctree.Node, labels as map of string to Target, ctx as Ctx) {
    if (len($n.children) == 0) {
        return cleanAttrs($n);
    }
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "myst_ref") {
            for (def x in refLink($c, $labels, $ctx)) {
                $kids[] = $x;
            }
        } else {
            $kids[] = resolveRefs($c, $labels, $ctx);
        }
    }
    return rebuilt($n, cleanedAttrs($n.attrs), $kids);
}

func cleanAttrs(n as doctree.Node) {
    if (not maps.has($n.attrs, LABEL_KEY)) {
        return $n;
    }
    $n.attrs = cleanedAttrs($n.attrs);
    return $n;
}

# cleanedAttrs is attrs without the label bookkeeping key.
func cleanedAttrs(attrs as map of string to string) {
    if (not maps.has($attrs, LABEL_KEY)) {
        return $attrs;
    }
    def out as map of string to string init {};
    for (def k in maps.keys($attrs)) {
        if ($k != LABEL_KEY) {
            $out[$k] = $attrs[$k];
        }
    }
    return $out;
}

func refLink(r as doctree.Node, labels as map of string to Target, ctx as Ctx) {
    if ($r.lang == "doc" or $r.lang == "download") {
        def text as string init $r.title;
        if ($text == "") {
            $text = $r.text;
        }
        def dl as doctree.Node init withChildren("link", [textOf($text)]);
        $dl.url = $r.text;
        return [$dl];
    }
    def key as string init strings.lower($r.text);
    if (not maps.has($labels, $key)) {
        def shown as string init $r.title;
        if ($shown == "") {
            $shown = $r.text;
        }
        return [
            diagNode(
                "warning",
                $r.level,
                "Unknown target \"" + $r.text + "\" in a " + '{' + $r.lang + '}' + " reference."),
            textOf($shown)
        ];
    }
    def t as Target init $labels[$key];
    if ($r.lang == "ref") {
        return [refNode($r, $t)];
    }
    def text as string init $r.title;
    if ($text == "") {
        $text = $t.title;
        chargeCopy($ctx, $text);
    }
    if ($text == "" and $r.lang == "eq") {
        $text = "(" + $r.text + ")";
    }
    if ($text == "") {
        $text = $r.text;
    }
    def l as doctree.Node init withChildren("link", [textOf($text)]);
    $l.url = "#" + $t.id;
    return [$l];
}

# refNode is a `{ref}` to a known target as a doctree `ref`: with an explicit
# title its text, else none when the renderer can show the target's own text
# (a heading's title, a figure's caption, a table's title), else the label.
func refNode(r as doctree.Node, t as Target) {
    def out as doctree.Node init mk("ref");
    $out.url = "#" + $t.id;
    if ($r.title != "") {
        $out.children = [textOf($r.title)];
    } elseif ($t.title == "") {
        $out.children = [textOf($r.text)];
    }
    return $out;
}

# --- diagnostics ----------------------------------------------------

func gatherDiags(n as doctree.Node) {
    def out as list of Diagnostic init [];
    for (def c in $n.children) {
        if ($c.kind == "myst_diag") {
            $out[] = Diagnostic{severity: $c.lang, line: $c.level, message: $c.text};
        } elseif (len($c.children) > 0) {
            for (def d in gatherDiags($c)) {
                $out[] = $d;
            }
        }
    }
    return $out;
}

func stripDiags(n as doctree.Node) {
    if (len($n.children) == 0) {
        return $n;
    }
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind != "myst_diag") {
            $kids[] = stripDiags($c);
        }
    }
    return rebuilt($n, $n.attrs, $kids);
}

func diagLine(d as Diagnostic) {
    return $d.line;
}

# run parses a document, resolves its references and contents, and collects
# its diagnostics.
func run(src as string, opts as Options) {
    if (len($src) > MAX_SOURCE) {
        throw Error{
            kind: "limit",
            message: "myst: document too large (over {MAX_SOURCE} characters)"
        };
    }
    def text as string init unified($src);
    def ctx as Ctx;
    $ctx.opts = $opts;
    $ctx.lines = strings.split($text, "\n");
    $ctx.state = kv.open();
    defer kv.close($ctx.state);
    kv.set($ctx.state, "nodes", "0", 0);
    kv.set($ctx.state, "block", "", 0);
    def doc as doctree.Node init withChildren("document", blocks($text, 1, $ctx, 0));
    if (hasContents($doc)) {
        $doc = contentsPass($doc, $ctx);
    }
    if (repeatsLabel($doc, $ctx)) {
        $doc = relabeled($doc, $ctx);
    }
    def labels as map of string to Target init {};
    $labels = collectLabels($doc, $labels);
    $doc = resolveRefs($doc, $labels, $ctx);
    def found as list of Diagnostic init [];
    def fm as string init frontMatter($src);
    if (strings.trim($fm) != "") {
        try {
            $doc.meta = markdown.frontMatterMeta($fm);
        } catch (e) {
            if ($e.kind != "markdown") {
                throw $e;
            }
            $found[] = Diagnostic{severity: "error", line: 1, message: $e.message};
        }
    }
    for (def d in gatherDiags($doc)) {
        $found[] = $d;
    }
    def diags as list of Diagnostic init lists.sortBy($found, diagLine);
    if (len($diags) > 0) {
        $doc = stripDiags($doc);
    }
    if ($opts.strict and len($diags) > 0) {
        mystFail("line {$diags[0].line}: {$diags[0].message}");
    }
    return Result{doc: $doc, diags: $diags};
}

func defaultOptions() {
    def o as Options;
    return $o;
}

/**
 * Parse MyST into a document tree: a `doctree.Node` whose `typeOf` is
 * `"document"`, walked with `doctree.findAll` / `doctree.text` and friends and
 * rendered with `doctree.render` / `doctree.renderPdf`. Problems are recovered
 * from (see `check`); a source over 2097152 characters, a document of over
 * 100000 nodes with its directives' content (each 64 characters of a URL or of
 * a title copied from a target count as one) and directives nested too deep are
 * a catchable kind `"limit"` error.
 * @param src {string} the MyST source
 * @param opts? {Options} the parse options; left out, the defaults (recovering, `$` maths and
 *   `:::` fences read)
 * @return {doctree.Node} the document root node
 * @throws {Error} kind `"myst"` on the first problem when `opts.strict` is set
 */
export func parse(src as string, opts? as Options) as doctree.Node {
    return run($src, $opts).doc;
}

/**
 * The problems in a document, in source order: unknown directives, roles,
 * options and reference targets, and directives that could not be built. An
 * empty list means the document is clean.
 * @param src {string} the MyST source
 * @return {list of Diagnostic} the problems found
 */
export func check(src as string) as list of Diagnostic {
    return run($src, defaultOptions()).diags;
}

/**
 * Render MyST to HTML. Safe by default: raw HTML is escaped (unless
 * `opts.allowRawHtml`) and link targets go through `doctree`'s URL filter.
 * @param src {string} the MyST source
 * @param opts? {Options} the parse and render options; left out, the defaults
 * @return {string} the rendered HTML
 * @throws {Error} kind `"myst"` on the first problem when `opts.strict` is set
 */
export func toHtml(src as string, opts? as Options) as string {
    def html as doctree.HtmlOptions;
    $html.allowRawHtml = $opts.allowRawHtml;
    return doctree.renderHtml(parse($src, $opts), $html);
}

/**
 * Render MyST to well-formed XHTML (void elements self-close).
 * @param src {string} the MyST source
 * @return {string} the rendered XHTML
 */
export func toXhtml(src as string) as string {
    return doctree.render("xhtml", parse($src));
}

/**
 * Render MyST to styled terminal text.
 * @param src {string} the MyST source
 * @return {string} the rendered text, with ANSI styling
 */
export func toAnsi(src as string) as string {
    return doctree.render("ansi", parse($src));
}

/**
 * The front matter of a document: the YAML between the `---` lines that open
 * it, without those lines, or "" when it has none. Decode it with `yaml`.
 * `parse` reads its known keys and other scalar values into the root's
 * `meta` (see `markdown.frontMatterMeta`); a list or map value under another
 * key is only here. A known key of the wrong shape is an error diagnostic on
 * line 1.
 * @param src {string} the MyST source
 * @return {string} the front matter's YAML text
 */
export func frontMatter(src as string) as string {
    def lines as list of string init strings.split(unified($src), "\n");
    def end as int init frontMatterEnd($lines);
    if ($end < 0) {
        return "";
    }
    return strings.join($lines[1..$end], "\n");
}

# --- writing a tree as MyST (M31.5) -------------------------------------

include "./doc_write_shared.inc.j";
include "./markdown_write.inc.j";

# mwKc is what the writer expresses of one kind: `fields`, `attrs`, and the
# attributes whose names match `pattern` ("" for none).
func mwKc(
    fields as list of string,
    attrs as list of string,
    pattern as string) as doctree.KindCaps {
    return doctree.KindCaps{
        fields: $fields,
        attrs: $attrs,
        attrPattern: $pattern,
        inner: [],
        unwrapped: false
    };
}

/**
 * What `write` expresses: what `markdown.WRITE_CAPS` does (as CommonMark,
 * maths as the `{math}` directive and role, metadata as front matter, which
 * `parse` always reads), and as directives and roles: admonitions of any
 * kind, figures with a caption and legend, topics and sidebars, rubrics,
 * containers, contents lists, epigraphs, abbreviations, `{sub}` / `{sup}`,
 * `{kbd}`, `{guilabel}` / `{menuselection}` spans and `{ref}`
 * cross-references. Any block writes its `id` as a `(label)=` target (an id
 * the reader would not take as it is, a slug of it, is refused). A heading's
 * `number` (`doctree.number`) is written in its attribute list, as Markdown
 * does. A table's title is the `{table}` directive's, raw HTML Markdown would
 * not read as one block a `{raw}` directive's, and a contents list without a
 * title is made again (`{contents}` with `:local:`). There is no line block,
 * citation, cite, underline or header-row count, and no figure or table
 * `number`.
 */
export def const WRITE_CAPS as doctree.Caps init doctree.Caps{
    name: "myst",
    extensions: "",
    kinds: {
        "document": mwKc(
            [
                "meta/title",
                "meta/subtitle",
                "meta/authors",
                "meta/date",
                "meta/lang",
                "meta/keywords",
                "meta/extra"
            ],
            [],
            ""),
        "heading": mwKc(["level"], [], MW_ATTR_NAME),
        "paragraph": mwKc([], ["id"], ""),
        "code": mwKc(["text", "lang"], ["info", "id"], ""),
        "list": mwKc(["ordered"], ["start", "id"], ""),
        "item": mwKc([], ["task", "checked"], ""),
        "definition_list": mwKc([], ["id"], ""),
        "def_term": mwKc([], [], ""),
        "def_desc": mwKc([], [], ""),
        "table": mwKc(["title"], ["id"], ""),
        "row": mwKc([], [], ""),
        "cell": mwKc(["align"], [], ""),
        "quote": mwKc([], ["class", "id"], ""),
        "admonition": mwKc(["lang", "title"], ["class", "id"], ""),
        "thematic_break": mwKc([], [], ""),
        "html_block": mwKc(["text"], [], ""),
        "page_break": mwKc([], [], ""),
        "footnote": mwKc([], ["label", "id", "backref"], ""),
        "figure": mwKc([], ["class", "width", "id"], ""),
        "caption": mwKc([], [], ""),
        "legend": mwKc([], [], ""),
        "topic": mwKc(["title"], ["class", "id"], ""),
        "rubric": mwKc([], ["class", "id"], ""),
        "container": mwKc([], ["class", "id"], ""),
        "math": mwKc(["text"], ["id"], ""),
        "toc": mwKc(["title"], ["depth", "id"], ""),
        "text": mwKc(["text"], [], ""),
        "codespan": mwKc(["text"], ["class"], ""),
        "strong": mwKc([], [], ""),
        "emphasis": mwKc([], [], ""),
        "strikethrough": mwKc([], [], ""),
        "highlight": mwKc([], [], ""),
        "subscript": mwKc([], [], ""),
        "superscript": mwKc([], [], ""),
        "link": mwKc(["url", "title"], [], MW_ATTR_NAME),
        "image": mwKc(["text", "url", "title"], [], MW_ATTR_NAME),
        "line_break": mwKc([], [], ""),
        "html_inline": mwKc(["text"], [], ""),
        "footnote_ref": mwKc(["text", "url"], ["id"], ""),
        "span": mwKc([], ["class"], ""),
        "abbr": mwKc(["title"], [], ""),
        "math_inline": mwKc(["text"], [], ""),
        "ref": mwKc(["url"], [], "")
    }
};

/**
 * Options for `write`. `WriteOptions{}` is the default.
 * @field width {int} the line width paragraphs are wrapped to, at the spaces
 *   of their text (0, the default: one line per paragraph)
 * @field bullet {string} an unordered list's bullet: "-" (the default),
 *   "*" or "+"
 * @field emphasis {string} the emphasis delimiter: "*" (the default) or
 *   "_"; the other is used where the preferred one cannot open or close
 * @field strong {string} the strong delimiter: "**" (the default) or
 *   "__", with the same fallback
 * @field headingStyle {string} "atx" (the default) or "setext" (levels
 *   1 and 2 underlined)
 * @field onLoss {string} "refuse" (the default): what MyST cannot express
 *   is a `"doctree"` error naming the node; "drop": it is left out
 * @field extension {func(doctree.Node) as string} writes an extension node
 *   (see `doctree.extensionName`), which is otherwise a loss: a block's MyST
 *   text or an inline's, used as it is. Output holding one is not read back
 */
export def struct WriteOptions {
    width as int,
    bullet as string init "-",
    emphasis as string init "*",
    strong as string init "**",
    headingStyle as string init "atx",
    onLoss as string init "refuse",
    extension as func(doctree.Node) as string
};

# mwReread reads written MyST back for the check that ends a write.
func mwReread(src as string, math as bool, meta as bool) as doctree.Node {
    return parse($src);
}

/**
 * Write a document tree (or a single block) as MyST that `parse` reads back
 * as the same tree: CommonMark where it serves, directives and roles where
 * it does not. What MyST cannot express (`WRITE_CAPS`, and shapes the table
 * cannot say) is refused, or left out with `onLoss` "drop"; the output is
 * read back before it is returned and must hold the whole tree, less what
 * "drop" left out (`doctree.difference`). A tree `parse` built writes back
 * as the tree itself. The options and checks are `markdown.write`'s.
 * @param tree {doctree.Node} the document (or block) to write
 * @param opts? {WriteOptions} the options (`WriteOptions{}` when left out)
 * @return {string} the MyST, ending in a newline (empty for an empty
 *   document)
 * @throws {Error} kind "doctree": a bad option; under "refuse", a loss or a
 *   construct MyST cannot write, naming its JSON Pointer in the tree's normal
 *   form; under either, output that reads back differently
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 */
export func write(tree as doctree.Node, opts? as WriteOptions) as string {
    def o as MwOpts init MwOpts{
        width: $opts.width,
        bullet: $opts.bullet,
        emphasis: $opts.emphasis,
        strong: $opts.strong,
        headingStyle: $opts.headingStyle,
        onLoss: $opts.onLoss,
        hook: $opts.extension
    };
    return mwWrite($tree, WRITE_CAPS, $o, true, "myst.write");
}
