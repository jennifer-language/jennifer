# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# A hand-rolled reStructuredText parser: its block dispatcher and inline scanner
# legitimately run past the L201 statement-count limit. Every other lint check
# stays active.
# lint-disable-file: L201

/**
 * A reStructuredText (rST) reader. `parse` turns rST source into a `doctree`
 * document tree (`doctree.Node`), the same tree `markdown.parse` builds, so one
 * set of renderers serves both formats: `toHtml` / `toXhtml` / `toAnsi` here,
 * and `doctree.render` / `doctree.renderPdf` / `doctree.findAll` on the tree.
 *
 * Covered: section titles (levels from the order the underline / overline styles
 * first appear), transitions, paragraphs, `::` literal blocks (indented and
 * quoted), doctest blocks, block quotes with attributions, line blocks, bullet
 * lists, enumerated lists (arabic, alphabetic and roman, `1.` / `1)` / `(1)`,
 * auto-numbered `#.`), definition lists with classifiers, field lists, option
 * lists, grid and simple tables (with row and column spans) and comments.
 * A lone top-level title is promoted to the document title
 * (and a lone subtitle under it), and a field list at the top becomes the
 * bibliographic `docinfo`. Inline: `*emphasis*`, `**strong**`, ``` ``literal`` ```,
 * interpreted text with roles (`emphasis`, `strong`, `literal`, `code`, `math`,
 * `sub`, `sup`, `title-reference` - the default -, `abbreviation`, `pep`, `rfc`),
 * inline targets and backslash escapes, with rST's rules for where markup may
 * start and end.
 *
 * Directives: the admonitions (`note`, `warning`, ... and `admonition`), `code`
 * / `code-block` / `sourcecode`, `math`, `image`, `figure`, `topic`, `sidebar`,
 * `rubric`, `epigraph` / `highlights` / `pull-quote`, `container`, `compound`,
 * `class`, `raw` (HTML, escaped unless allowed), `contents`, `list-table` and
 * `csv-table` (inline data), each with `:class:` and `:name:`. `include` and
 * every other way of reading a file are refused.
 *
 * References: named (`name_`, `` `a phrase`_ ``), anonymous (`name__`), with an
 * embedded URI (`` `text <https://...>`_ ``) or alias (`` `text <name_>`_ ``),
 * to external, internal (`.. _name:`) and indirect targets and to section
 * titles; standalone URLs and email addresses; footnotes (`[1]_`, `[#]_`,
 * `[#label]_`, `[*]_`) and citations (`[CIT2002]_`), with links back; and
 * substitutions (`|name|`, `|name|_`) defined with `replace`, `unicode` or
 * `image`. A reference to an unknown target stays as its source text and is
 * reported by `check`.
 *
 * Parsing is lenient: malformed markup is kept as text and never throws.
 * `check` reports what was wrong as `Diagnostic`s; `Options{strict: true}` turns
 * the first warning or error into a catchable `"rst"` error. A document that
 * nests too deep or holds too many nodes is a kind `"limit"` error. There is no
 * file I/O: nothing in a document can read from the host.
 * @module rst
 * @note Lenient by default: `check` lists the problems, `strict: true` throws
 *   the first.
 * @example
 * use io;
 * import "rst.j" as rst;
 * io.printf("%s\n", rst.toHtml("Title\n=====\n\nSome *emphasis* and ``code``."));
 * io.printf("%s\n", rst.toAnsi("- one\n- two\n\n  continued"));
 */
import "./doctree.j" as doctree;
import "./csv.j" as csv;
use strings;
use regex;
use channel;
use convert;
use lists;
use maps;

/**
 * Options for `parse`, `parseChecked` and `toHtml`. `Options{}` is what
 * `parse` and `toHtml` do without it.
 * @field strict {bool} throw the first warning or error as an `"rst"` error
 *   instead of recovering from it
 * @field allowRawHtml {bool} pass raw HTML through when rendering (trusted
 *   input only); escaped by default
 * @field initialHeadingLevel {int} the HTML level of the top heading, 1-6
 *   (default 1). Deeper sections follow from it, capped at 6
 * @field noTitlePromotion {bool} keep a lone top-level title as an ordinary
 *   section heading instead of promoting it to the document title
 */
export def struct Options {
    strict as bool,
    allowRawHtml as bool,
    initialHeadingLevel as int init 1,
    noTitlePromotion as bool
};

/**
 * One problem found in a document.
 * @field severity {string} `"warning"` (recovered from, likely unintended) or
 *   `"error"` (markup that could not be read as written)
 * @field line {int} the 1-based source line it was found on
 * @field message {string} what went wrong
 */
export def struct Diagnostic {
    severity as string,
    line as int,
    message as string
};

# The nesting-depth cap, total-node budget and input size cap that turn a
# pathological document into a catchable "limit" error rather than unbounded
# recursion or allocation. The figures match the markdown module's. The node
# budget is counted while blocks are parsed (`addCount`), so a document over it
# fails before the rest of it is built.
def const MAX_DEPTH as int init 100;
def const MAX_NODES as int init 100000;
def const MAX_SOURCE as int init 2097152;

# The characters a section adornment, a transition or a quoted literal block may
# be drawn with: every printable 7-bit ASCII punctuation character.
def const ADORNMENT as string init '!"#$%&()*+,-./:;<=>?@[\]^_`{|}~' + "'";

# The bibliographic fields docinfo keeps, and the two that become topics.
def const DOCINFO_TOPICS as list of string init ["dedication", "abstract"];

def const BULLET_RE as string init '^([-*+\x{2022}\x{2023}\x{2043}])( +|$)';
def const ENUM_PARENS_RE as string init '^\(([0-9]+|[a-zA-Z]|[ivxlcdmIVXLCDM]+|#)\)( +|$)';
def const ENUM_RE as string init '^([0-9]+|[a-zA-Z]|[ivxlcdmIVXLCDM]+|#)([.)])( +|$)';
def const LINE_BLOCK_RE as string init '^\|( +|$)';
def const DOCTEST_RE as string init '^>>>( |$)';
def const ATTRIBUTION_RE as string init '^(---?|\x{2014}) *([^ -].*)$';
def const TARGET_RE as string init '^\.\. +_';
def const ANON_TARGET_RE as string init '^__( +|$)';
def const FOOTNOTE_DEF_RE as string init '^\.\. +\[([^\]\s]+)\]( +|$)';
def const SUBST_DEF_RE as string init '^\.\. +\|([^|\s](?:[^|]*[^|\s])?)\| +' +
    '([A-Za-z0-9]+(?:[-_+:.][A-Za-z0-9]+)*) ?::( +|$)';
def const OPTION_LINE_RE as string init '^:([^:\s][^:]*):(?: +(.*))?$';
def const DIRECTIVE_RE as string init '^\.\. +([A-Za-z0-9]+(?:[-_+:.][A-Za-z0-9]+)*) ?::( +|$)';
def const ROMAN_RE as string init '^m{0,4}(cm|cd|d?c{0,3})(xc|xl|l?x{0,3})(ix|iv|v?i{0,3})$';
# One option of an option list (`-a`, `--long`, `/V`, `+x`), with an optional
# argument after a space or `=`.
def const OPTION_RE as string init '(?:-[A-Za-z0-9]|--[A-Za-z0-9][A-Za-z0-9_-]*' +
    '|/[A-Za-z0-9]+|\+[A-Za-z0-9])' + '(?:[ =](?:<[^<>]+>|[A-Za-z][A-Za-z0-9_-]*))?';

# The result of one block-level step: the nodes it produced and the index of the
# first line it did not consume.
def struct Step {
    nodes as list of doctree.Node,
    next as int
};

# An indented block cut out of the line list, dedented. `next` is the first line
# after it (trailing blank lines excluded); `blankFinish` says whether a blank
# line or the end of input follows it, which a list or quote needs to end well.
# `indent` is how far its lines were dedented (the first line's cut when that
# line holds text, else the common indent of the rest, `restIndent`), so a
# node in it starts `indent` columns right of where the dedented line puts it;
# `col` is the source column (0-based) of its dedented lines when the caller
# sets it.
def struct IndentBlock {
    lines as list of string,
    next as int,
    blankFinish as bool,
    indent as int,
    restIndent as int,
    col as int
};

# What sits at a line when it is read as a section title or a transition.
def struct TitleScan {
    found as bool,
    transition as bool,
    text as string,
    style as string,
    next as int,
    warn as string
};

# An enumerated-list marker: its format ("period" / "rparen" / "parens"), the
# enumerator text, and the column the item text starts at.
def struct EnumScan {
    ok as bool,
    format as string,
    text as string,
    end as int
};

# A field-list marker: the field name and the column the body starts at.
def struct FieldScan {
    ok as bool,
    name as string,
    end as int
};

# One line of a line block, before nesting: its indent and the parts of its text
# (the line's own and its continuation lines').
def struct LineEntry {
    indent as int,
    parts as list of string,
    line as int
};

# A nested line block built from the entries starting at some index.
def struct LineBuild {
    node as doctree.Node,
    next as int
};

# A hyperlink target block read apart: anonymous or not, the name as written,
# and what follows the colon.
def struct TargetScan {
    ok as bool,
    anon as bool,
    name as string,
    rest as string
};

# A directive block split into its `:name: value` options and its content lines,
# from the block's line `start` on. `problem` is what is wrong with the options.
def struct DirectiveBody {
    options as map of string to string,
    content as list of string,
    start as int,
    problem as string
};

/**
 * A parsed document and the problems found on the way, as `parseChecked`
 * returns them.
 * @field doc {doctree.Node} the document root node, as `parse` returns it
 * @field diags {list of Diagnostic} the problems, as `check` lists them
 */
export def struct Result {
    doc as doctree.Node,
    diags as list of Diagnostic
};

include "./rst_inline.inc.j";
include "./rst_refs.inc.j";
include "./rst_tables.inc.j";
include "./rst_directives.inc.j";

func rstFail(msg as string) {
    throw Error{kind: "rst", message: $msg};
}

# rstLimit raises a reached budget (source size, nesting depth, node or table
# cell count): kind "limit", the generic kind for a cap.
func rstLimit(msg as string) {
    throw Error{kind: "limit", message: "rst: " + $msg};
}

# addCount adds the nodes under `n` to a running count and checks the node
# budget. Each loop that collects nodes keeps one, started at what the document
# holds before it, so nothing grows past the budget before it fails.
func addCount(count as int, n as doctree.Node) {
    return addNodes($count, countNodes($n));
}

func addNodes(count as int, k as int) as int {
    def total as int init $count + $k;
    if ($total > MAX_NODES) {
        rstLimit("document too large (over {MAX_NODES} nodes)");
    }
    return $total;
}

# Where a block is read: its nesting depth, and how many nodes the document
# holds before it, so that every loop counts against the whole document.
def struct Nest {
    depth as int,
    nodes as int
};

# deeper is one level into `nest`, `count` nodes into the document.
func deeper(nest as Nest, count as int) as Nest {
    return Nest{depth: $nest.depth + 1, nodes: $count};
}

# Nodes are built from a zero value, not a struct literal: a literal of another
# module's struct must name every field unless that module is installed in the
# system module dir, which the in-tree tests do not have.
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

# withChildren copies `kids`; where they are a whole block's, build the node
# with `mk` and assign its children instead.
func withChildren(kind as string, kids as list of doctree.Node) {
    def n as doctree.Node init mk($kind);
    $n.children = $kids;
    return $n;
}

# diagNode is a placeholder for a problem, kept in the tree where it was found
# (a declarations-only module has nowhere else to collect it) and lifted out by
# `run` before the tree is returned. The severity rides in `lang` and the line in
# `level`.
func diagNode(severity as string, line as int, message as string) {
    def n as doctree.Node init mk("rst_diag");
    $n.lang = $severity;
    $n.level = $line;
    $n.text = $message;
    return $n;
}

func oneStep(node as doctree.Node, next as int) {
    return Step{nodes: [$node], next: $next};
}

func noStep(next as int) {
    return Step{nodes: [], next: $next};
}

# indentOf counts the spaces a line starts with. Another white-space character
# (a no-break space) is text.
func indentOf(line as string) {
    if (not strings.startsWith($line, " ")) {
        return 0;
    }
    return len($line) - len(strings.trimLeftSet($line, " "));
}

# --- input normalisation -------------------------------------------

# normalize splits the source into lines the parser can index by column: the
# byte-order mark goes, CR LF and lone CR become LF, tabs expand to 8-column
# stops, form feeds and vertical tabs become spaces, and trailing whitespace is
# stripped (so a whitespace-only line is "").
func normalize(src as string) {
    if (len($src) > MAX_SOURCE) {
        rstLimit("document too large (over {MAX_SOURCE} characters)");
    }
    def s as string init $src;
    if (strings.startsWith($s, "\uFEFF")) {
        $s = $s[1..];
    }
    $s = strings.replace($s, "\r\n", "\n");
    $s = strings.replace($s, "\r", "\n");
    $s = strings.replace($s, "\u000C", " ");
    $s = strings.replace($s, "\u000B", " ");
    def out as list of string init [];
    for (def line in strings.split($s, "\n")) {
        if (strings.contains($line, "\t")) {
            $out[] = strings.trimRight(expandTabs($line));
        } else {
            $out[] = strings.trimRight($line);
        }
    }
    return $out;
}

func expandTabs(line as string) {
    def out as list of string init [];
    def col as int init 0;
    for (def c in strings.chars($line)) {
        if ($c == "\t") {
            def pad as int init 8 - ($col % 8);
            $out[] = strings.replicate(" ", $pad);
            $col = $col + $pad;
        } else {
            $out[] = $c;
            $col = $col + 1;
        }
    }
    return strings.join($out, "");
}

# --- line classification -------------------------------------------

# adornChar returns the punctuation character a line is drawn with when the
# whole line is one repeated character (a section adornment or a transition),
# else "".
func adornChar(line as string) {
    if (len($line) == 0) {
        return "";
    }
    def c as string init $line[0..1];
    if (not strings.contains(ADORNMENT, $c)) {
        return "";
    }
    if ($line != strings.replicate($c, len($line))) {
        return "";
    }
    return $c;
}

# titleAt reads the line at i as a section title (overline + title + underline,
# or title + underline) or a transition. A line that opens another body element
# (a bullet, a field, `..`) is that element, whatever is under it. A short
# underline still makes a title (with a warning) once it is 4 characters long; a
# shorter one is ordinary text.
func titleAt(lines as list of string, i as int) {
    def none as TitleScan init TitleScan{
        found: false,
        transition: false,
        text: "",
        style: "",
        next: $i,
        warn: ""
    };
    def n as int init len($lines);
    def line as string init $lines[$i];
    def c0 as string init adornChar($line);
    if ($c0 != "") {
        if ($i + 2 < $n and len($lines[$i + 1]) > 0 and adornChar($lines[$i + 2]) == $c0 and
            not opensOther($lines, $i)) {
            def text as string init strings.trim($lines[$i + 1]);
            def warn as string init "";
            if ($lines[$i + 2] != $line) {
                $warn = "Title overline & underline mismatch.";
            } elseif (len($line) < len($text)) {
                $warn = "Title overline too short.";
            }
            return TitleScan{
                found: true,
                transition: false,
                text: $text,
                style: "o" + $c0,
                next: $i + 3,
                warn: $warn
            };
        }
        if (len($line) >= 4 and ($i + 1 >= $n or len($lines[$i + 1]) == 0)) {
            return TitleScan{
                found: true,
                transition: true,
                text: "",
                style: "",
                next: $i + 1,
                warn: ""
            };
        }
        return $none;
    }
    if ($i + 1 >= $n) {
        return $none;
    }
    def c1 as string init adornChar($lines[$i + 1]);
    if ($c1 == "") {
        return $none;
    }
    def title as string init strings.trim($line);
    def warn as string init "";
    if (len($lines[$i + 1]) < len($title)) {
        if (len($lines[$i + 1]) < 4) {
            return $none;
        }
        $warn = "Title underline too short.";
    }
    if (opensOther($lines, $i)) {
        return $none;
    }
    return TitleScan{
        found: true,
        transition: false,
        text: $title,
        style: "u" + $c1,
        next: $i + 2,
        warn: $warn
    };
}

# indentedBlock cuts out the indented block starting at lines[start]: the lines
# that are blank or indented past column 0, up to the first non-blank line at
# column 0, without trailing blank lines, dedented by their smallest indent.
# With firstIndent >= 0 the first line is a list item's, field's or directive's
# first line: it is cut at that column instead and takes no part in the minimum.
func indentedBlock(lines as list of string, start as int, firstIndent as int) {
    def n as int init len($lines);
    def from as int init $start;
    if ($firstIndent >= 0) {
        $from = $start + 1;
    }
    def minInd as int init -1;
    def last as int init $from;
    def j as int init $from;
    while ($j < $n) {
        def line as string init $lines[$j];
        if (len($line) > 0) {
            def ind as int init indentOf($line);
            if ($ind == 0) {
                break;
            }
            if ($minInd < 0 or $ind < $minInd) {
                $minInd = $ind;
            }
            $last = $j + 1;
        }
        $j = $j + 1;
    }
    def out as list of string init [];
    if ($firstIndent >= 0) {
        def first as string init $lines[$start];
        if (len($first) > $firstIndent) {
            $out[] = $first[$firstIndent..];
        } else {
            $out[] = "";
        }
    }
    for (def k in $from..$last) {
        def line as string init $lines[$k];
        if (len($line) == 0) {
            $out[] = "";
        } else {
            $out[] = $line[$minInd..];
        }
    }
    def blankFinish as bool init $last >= $n or len($lines[$last]) == 0;
    def restIndent as int init 0;
    if ($minInd > 0) {
        $restIndent = $minInd;
    }
    def indent as int init $restIndent;
    if ($firstIndent >= 0 and len($out[0]) > 0) {
        $indent = $firstIndent;
    }
    return IndentBlock{
        lines: $out,
        next: $last,
        blankFinish: $blankFinish,
        indent: $indent,
        restIndent: $restIndent,
        col: 0
    };
}

# itemBlock cuts out a list item's body, its marker `indent` columns wide. With
# text after the marker the indent is known, as in docutils: every line is cut
# at that column, and a line indented less ends the item, so deeper lines keep
# their extra indent (`- a::` opens an indented literal block). A marker
# alone on its line leaves the indent to the lines after it (indentedBlock).
func itemBlock(lines as list of string, start as int, indent as int) {
    if (len($lines[$start]) <= $indent) {
        return indentedBlock($lines, $start, $indent);
    }
    def n as int init len($lines);
    def pad as string init strings.replicate(" ", $indent);
    def out as list of string init [$lines[$start][$indent..]];
    def last as int init $start + 1;
    def j as int init $start + 1;
    while ($j < $n) {
        def line as string init $lines[$j];
        if (len($line) > 0) {
            if (not strings.startsWith($line, $pad)) {
                break;
            }
            $last = $j + 1;
        }
        $j = $j + 1;
    }
    for (def k in $start + 1..$last) {
        def line as string init $lines[$k];
        if (len($line) == 0) {
            $out[] = "";
        } else {
            $out[] = $line[$indent..];
        }
    }
    return IndentBlock{
        lines: $out,
        next: $last,
        blankFinish: $last >= $n or len($lines[$last]) == 0,
        indent: $indent,
        restIndent: $indent,
        col: 0
    };
}

# --- the block parser ----------------------------------------------

# parseBlocks parses a run of lines that starts at column 0 (a whole document, or
# the dedented content of a list item, quote or field) into block nodes. `base` is
# the source line number of lines[0], for diagnostics. Section titles are only
# read at the top level (`top`); anywhere else they are an error and left out.
# A section heading carries its nesting depth in `level` here; `promote` maps
# depths to heading levels once the whole document is known. `col` is the
# source column (0-based) of the lines' column 0, so a block starting at line i
# is at `base + i`, column `col + 1`: parseBlocks gives that position to every
# node a step returns without one.
func parseBlocks(lines as list of string, base as int, col as int, nest as Nest, top as bool) {
    if ($nest.depth > MAX_DEPTH) {
        rstLimit("document nests too deep (over {MAX_DEPTH} levels)");
    }
    def out as list of doctree.Node init [];
    def styles as list of string init [];
    def cur as int init 0;
    def n as int init len($lines);
    def i as int init 0;
    def count as int init $nest.nodes;
    def counted as int init 0;
    while ($i < $n) {
        while ($counted < len($out)) {
            $count = addCount($count, $out[$counted]);
            $counted = $counted + 1;
        }
        $nest.nodes = $count;
        def line as string init $lines[$i];
        if (len($line) == 0) {
            $i = $i + 1;
            continue;
        }
        if (indentOf($line) > 0) {
            def q as Step init blockQuote($lines, $i, $base, $col, $nest);
            for (def x in $q.nodes) {
                $out[] = $x;
            }
            $i = $q.next;
            continue;
        }
        def ts as TitleScan init titleAt($lines, $i);
        if ($ts.found and not $top) {
            # As in docutils, the title (or transition) is refused, not kept.
            def what as string init "Unexpected section title.";
            if ($ts.transition) {
                $what = "Unexpected section title or transition.";
            }
            $out[] = diagNode("error", $base + $i, $what);
            $i = $ts.next;
            continue;
        }
        if ($ts.found and $ts.transition) {
            $out[] = placed(mk("thematic_break"), $base + $i, $col + 1);
            $i = $ts.next;
            continue;
        }
        if ($ts.found) {
            if ($ts.warn != "") {
                $out[] = diagNode("warning", $base + $i, $ts.warn);
            }
            def idx as int init lists.indexOf($styles, $ts.style);
            def lvl as int init $idx + 1;
            if ($idx < 0) {
                $styles[] = $ts.style;
                $lvl = len($styles);
            }
            if ($lvl > $cur + 1) {
                $out[] = diagNode("error", $base + $i, "Title level inconsistent.");
            }
            $cur = $lvl;
            def h as doctree.Node init withChildren(
                "heading",
                inlineNodes($ts.text, $base + $i, $count));
            $h.level = $lvl;
            $h.line = $base + $i;
            $h.col = $col + 1;
            $out[] = $h;
            $i = $ts.next;
            continue;
        }
        def st as Step init bodyBlock($lines, $i, $base, $col, $nest);
        for (def x in $st.nodes) {
            $out[] = $x;
            if ($x.line == 0 and not strings.startsWith($x.kind, "rst_")) {
                $out[len($out) - 1].line = $base + $i;
                $out[len($out) - 1].col = $col + 1;
            }
        }
        $i = $st.next;
    }
    if (hasKind($out, "rst_class")) {
        $out = applyClasses($out);
    }
    return $out;
}

# bodyBlock parses the one body element that starts at the column-0 line i: an
# explicit markup block, a list, a line block, a doctest block, a definition list
# or a paragraph.
func bodyBlock(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def line as string init $lines[$i];
    if ($line == ".." or strings.startsWith($line, ".. ")) {
        return explicitBlock($lines, $i, $base, $col, $nest);
    }
    if (regex.matches(ANON_TARGET_RE, $line)) {
        def ablk as IndentBlock init indentedBlock($lines, $i, 3);
        def anon as doctree.Node init targetNode(
            "__: " + strings.join($ablk.lines, " "),
            $base + $i);
        if ($anon.kind != "rst_target") {
            return Step{
                nodes: [
                    diagNode("error", $base + $i, "Anonymous hyperlink target without a URI."),
                    withChildren("paragraph", [textOf("__")])
                ],
                next: $ablk.next
            };
        }
        return oneStep($anon, $ablk.next);
    }
    if (regex.matches(GRID_TOP_RE, $line)) {
        return gridTable($lines, $i, $base, $col, $nest);
    }
    if (regex.matches(SIMPLE_TOP_RE, $line)) {
        return simpleTable($lines, $i, $base, $col, $nest);
    }
    if (regex.matches(BULLET_RE, $line)) {
        return bulletList($lines, $i, $base, $col, $nest);
    }
    def es as EnumScan init scanEnum($line);
    if ($es.ok and enumStartsList($lines, $i, $es)) {
        return enumList($lines, $i, $base, $col, $nest);
    }
    if (scanField($line).ok) {
        return fieldList($lines, $i, $base, $col, $nest);
    }
    if (optionStart($lines, $i)) {
        return optionList($lines, $i, $base, $col, $nest);
    }
    if (regex.matches(LINE_BLOCK_RE, $line)) {
        return lineBlock($lines, $i, $base, $col, $nest);
    }
    if (regex.matches(DOCTEST_RE, $line)) {
        return doctestBlock($lines, $i);
    }
    return textBlock($lines, $i, $base, $col, $nest);
}

# startsBody reports whether the column-0 line k opens a body element other
# than text, or is an adornment line: such a line ends a definition list, as in
# docutils, rather than being read as its next term.
func startsBody(lines as list of string, k as int) as bool {
    return adornChar($lines[$k]) != "" or opensOther($lines, $k);
}

# opensOther reports whether the column-0 line k opens a body element other
# than text (bodyBlock's tests).
func opensOther(lines as list of string, k as int) as bool {
    def line as string init $lines[$k];
    if ($line == ".." or strings.startsWith($line, ".. ") or regex.matches(ANON_TARGET_RE, $line) or
        regex.matches(GRID_TOP_RE, $line) or regex.matches(SIMPLE_TOP_RE, $line) or
        regex.matches(BULLET_RE, $line) or scanField($line).ok or optionStart($lines, $k) or
        regex.matches(LINE_BLOCK_RE, $line) or regex.matches(DOCTEST_RE, $line)) {
        return true;
    }
    def es as EnumScan init scanEnum($line);
    return $es.ok and enumStartsList($lines, $k, $es);
}

# placed is `n` read at `line`, `col` (1-based). For a leaf or a small node:
# a node with a subtree gets its position set in place, as `placed` copies it.
func placed(n as doctree.Node, line as int, col as int) {
    $n.line = $line;
    $n.col = $col;
    return $n;
}

# bodyPos is the position, `[line, col]`, of the body of a field or option
# read from `blk` (its first line on source line `line`, its lines at source
# column `col`): where its text starts, on the first line that holds any.
# An empty body has none (`[0, 0]`).
func bodyPos(blk as IndentBlock, line as int, col as int) as list of int {
    for (def k in 0..len($blk.lines)) {
        if (len($blk.lines[$k]) > 0) {
            def ind as int init $blk.restIndent;
            if ($k == 0) {
                $ind = $blk.indent;
            }
            return [$line + $k, $col + $ind + indentOf($blk.lines[$k]) + 1];
        }
    }
    return [0, 0];
}

# --- paragraphs, literal blocks, definition lists -------------------

# textBlock reads a run of text lines: a definition list when the first line is a
# one-line term with an indented definition right under it, else a paragraph. A
# paragraph ending in `::` introduces the literal block that follows it.
func textBlock(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def n as int init len($lines);
    if ($i + 1 < $n and len($lines[$i + 1]) > 0 and indentOf($lines[$i + 1]) > 0) {
        return definitionList($lines, $i, $base, $col, $nest);
    }
    def j as int init $i;
    while ($j < $n and len($lines[$j]) > 0 and indentOf($lines[$j]) == 0) {
        $j = $j + 1;
    }
    def text as string init strings.join($lines[$i..$j], " ");
    def literal as bool init strings.endsWith($text, "::");
    if ($literal) {
        $text = literalMarkerText($text);
    }
    def out as list of doctree.Node init [];
    if ($text != "") {
        def kids as list of doctree.Node init inlineNodes($text, $base + $i, $nest.nodes);
        if (len($kids) > 0) {
            # A paragraph of nothing (a lone `\`) is left out.
            $out[] = mk("paragraph");
            $out[0].children = $kids;
        }
    }
    if ($literal) {
        def lit as Step init literalBlock($lines, $j, $base, $col);
        for (def x in $lit.nodes) {
            $out[] = $x;
        }
        $j = $lit.next;
    } elseif ($j < $n and len($lines[$j]) > 0) {
        $out[] = diagNode("error", $base + $j, "Unexpected indentation.");
    }
    return Step{nodes: $out, next: $j};
}

# literalMarkerText applies the `::` rules to a paragraph's text: a lone `::`
# leaves no paragraph, `text ::` drops the marker, and `text::` keeps one colon.
func literalMarkerText(text as string) {
    if ($text == "::") {
        return "";
    }
    def body as string init $text[..len($text) - 2];
    if (strings.endsWith($body, " ")) {
        return strings.trimRight($body);
    }
    return $text[..len($text) - 1];
}

# literalBlock reads the literal block a `::` paragraph introduces, from line j
# (just past the paragraph): an indented block, kept verbatim but dedented, or a
# quoted block of unindented lines that all start with the same punctuation.
func literalBlock(lines as list of string, j as int, base as int, col as int) {
    def n as int init len($lines);
    def k as int init $j;
    while ($k < $n and len($lines[$k]) == 0) {
        $k = $k + 1;
    }
    if ($k < $n and indentOf($lines[$k]) > 0) {
        def blk as IndentBlock init indentedBlock($lines, $k, -1);
        def code as doctree.Node init placed(mk("code"), $base + $k, $col + $blk.indent + 1);
        $code.text = strings.join($blk.lines, "\n");
        $code.attrs = {"class": "literal-block"};
        return oneStep($code, $blk.next);
    }
    if ($k < $n and $k > $j and strings.contains(ADORNMENT, $lines[$k][0..1])) {
        return quotedLiteral($lines, $k, $base, $col);
    }
    return oneStep(diagNode("warning", $base + $k, "Literal block expected; none found."), $j);
}

func quotedLiteral(lines as list of string, k as int, base as int, col as int) {
    def n as int init len($lines);
    def q as string init $lines[$k][0..1];
    def parts as list of string init [];
    def e as int init $k;
    while ($e < $n and len($lines[$e]) > 0 and strings.startsWith($lines[$e], $q)) {
        $parts[] = $lines[$e];
        $e = $e + 1;
    }
    def code as doctree.Node init placed(mk("code"), $base + $k, $col + 1);
    $code.text = strings.join($parts, "\n");
    $code.attrs = {"class": "literal-block"};
    if ($e < $n and len($lines[$e]) > 0) {
        return Step{
            nodes: [$code, diagNode("error", $base + $e, "Inconsistent literal block quoting.")],
            next: $e
        };
    }
    return oneStep($code, $e);
}

# definitionList reads definition list items: a one-line term (with optional
# ` : classifier`s) and its indented definition. Items may be separated by blank
# lines; the list ends at the first line that is not another term.
func definitionList(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def count as int init $nest.nodes;
    def kids as list of doctree.Node init [];
    def j as int init $i;
    def next as int init $i;
    while (isDefinitionStart($lines, $j)) {
        $kids[] = placed(definitionTerm($lines[$j], $base + $j, $count), $base + $j, $col + 1);
        $count = addCount($count, $kids[len($kids) - 1]);
        def blk as IndentBlock init indentedBlock($lines, $j + 1, -1);
        $kids[] = mk("def_desc");
        $kids[len($kids) - 1].children = parseBlocks(
            $blk.lines,
            $base + $j + 1,
            $col + $blk.indent,
            deeper($nest, $count),
            false);
        $kids[len($kids) - 1].line = $base + $j + 1;
        $kids[len($kids) - 1].col = $col + $blk.indent + 1;
        $count = addCount($count, $kids[len($kids) - 1]);
        $next = $blk.next;
        def k as int init skipBlank($lines, $next);
        if (isDefinitionStart($lines, $k) and not startsBody($lines, $k)) {
            $j = $k;
            continue;
        }
        if (not $blk.blankFinish) {
            $kids[] = diagNode(
                "warning",
                $base + $next,
                "Definition list ends without a blank line; unexpected unindent.");
        }
        break;
    }
    $kids = compactDescs($kids);
    def dl as doctree.Node init mk("definition_list");
    $dl.children = $kids;
    return oneStep($dl, $next);
}

func isDefinitionStart(lines as list of string, j as int) {
    def n as int init len($lines);
    if ($j + 1 >= $n or len($lines[$j]) == 0 or indentOf($lines[$j]) > 0) {
        return false;
    }
    return len($lines[$j + 1]) > 0 and indentOf($lines[$j + 1]) > 0;
}

func skipBlank(lines as list of string, j as int) {
    def k as int init $j;
    while ($k < len($lines) and len($lines[$k]) == 0) {
        $k = $k + 1;
    }
    return $k;
}

# definitionTerm builds a `def_term`: the term, then each classifier after a
# ` : ` as a delimiter span and a classifier span (docutils' HTML shape).
func definitionTerm(line as string, lineNo as int, count as int) {
    def parts as list of string init regex.split(' +: +', $line);
    def kids as list of doctree.Node init inlineNodes($parts[0], $lineNo, $count);
    def total as int init $count + len($kids);
    for (def cls in $parts[1..]) {
        def delim as doctree.Node init withChildren("span", [textOf(":")]);
        $delim.attrs = {"class": "classifier-delimiter"};
        $kids[] = $delim;
        $kids[] = textOf(" ");
        def span as doctree.Node init withChildren("span", inlineNodes($cls, $lineNo, $total));
        $span.attrs = {"class": "classifier"};
        # The delimiter span, its text and the space before the classifier.
        $total = addNodes(addCount($total, $span), 3);
        $kids[] = $span;
    }
    return withChildren("def_term", $kids);
}

# --- block quotes ----------------------------------------------------

# blockQuote reads the indented block at line i as one or more block quotes: an
# attribution (`-- Author`) closes a quote, and anything after it starts the next.
func blockQuote(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def blk as IndentBlock init indentedBlock($lines, $i, -1);
    def out as list of doctree.Node init [];
    def count as int init $nest.nodes;
    def n as int init len($blk.lines);
    def qcol as int init $col + $blk.indent;
    # Each quote starts at line `at` of the block.
    def at as int init 0;
    while ($at < $n) {
        def qbase as int init $base + $i + $at;
        def a as int init attributionAt($blk.lines, $at);
        def stop as int init $a;
        if ($a < 0) {
            $stop = $n;
        }
        def body as list of doctree.Node init parseBlocks(
            $blk.lines[$at..$stop],
            $qbase,
            $qcol,
            deeper($nest, $count),
            false);
        if ($a < 0 and onlyDiags($body)) {
            # A quote of nothing (an indented `----`, say) is left out.
            $out = lists.concat($out, $body);
            break;
        }
        if ($a >= 0) {
            $stop = $a + 1;
            while ($stop < $n and len($blk.lines[$stop]) > 0) {
                $stop = $stop + 1;
            }
            $body[] = placed(
                attribution($blk.lines[$a..$stop], $base + $i + $a, $count),
                $base + $i + $a,
                $qcol + 1);
        }
        $out[] = withChildren("quote", $body);
        $out[len($out) - 1].line = $qbase;
        $out[len($out) - 1].col = $qcol + 1;
        $count = addCount($count, $out[len($out) - 1]);
        $at = skipBlank($blk.lines, $stop);
    }
    if (not $blk.blankFinish) {
        $out[] = diagNode(
            "warning",
            $base + $blk.next,
            "Block quote ends without a blank line; unexpected unindent.");
    }
    return Step{nodes: $out, next: $blk.next};
}

# onlyDiags reports whether a body holds nothing but diagnostics.
func onlyDiags(kids as list of doctree.Node) as bool {
    for (def k in $kids) {
        if ($k.kind != "rst_diag") {
            return false;
        }
    }
    return true;
}

# attributionAt finds the first attribution line in the dedented quote that
# starts at line `from`: a column-0 line starting with `--`, `---` or an em
# dash, right after a blank line. -1 if there is none.
func attributionAt(q as list of string, from as int) {
    for (def k in $from + 1..len($q)) {
        if (len($q[$k - 1]) == 0 and regex.matches(ATTRIBUTION_RE, $q[$k])) {
            return $k;
        }
    }
    return -1;
}

func attribution(alines as list of string, lineNo as int, count as int) {
    def parts as list of string init [];
    for (def l in $alines) {
        $parts[] = strings.trim($l);
    }
    def m as regex.Match init regex.find(ATTRIBUTION_RE, strings.join($parts, " "));
    def kids as list of doctree.Node init [textOf("\u2014")];
    for (def x in inlineNodes($m.groups[1], $lineNo, $count)) {
        $kids[] = $x;
    }
    def p as doctree.Node init mk("paragraph");
    $p.children = $kids;
    $p.attrs = {"class": "attribution"};
    return $p;
}

# --- bullet and enumerated lists --------------------------------------

func bulletList(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def count as int init $nest.nodes;
    def n as int init len($lines);
    def bullet as string init $lines[$i][0..1];
    def items as list of doctree.Node init [];
    def j as int init $i;
    def next as int init $i;
    def diags as list of doctree.Node init [];
    while ($j < $n) {
        def m as regex.Match init regex.find(BULLET_RE, $lines[$j]);
        if ($m.start != 0 or $m.groups[0] != $bullet) {
            break;
        }
        def blk as IndentBlock init itemBlock($lines, $j, $m.end);
        $items[] = mk("item");
        $items[len($items) - 1].children = parseBlocks(
            $blk.lines,
            $base + $j,
            $col + $blk.indent,
            deeper($nest, $count),
            false);
        $items[len($items) - 1].line = $base + $j;
        $items[len($items) - 1].col = $col + 1;
        $count = addCount($count, $items[len($items) - 1]);
        $next = $blk.next;
        def k as int init skipBlank($lines, $next);
        if ($k < $n and strings.startsWith($lines[$k], $bullet) and
            regex.matches(BULLET_RE, $lines[$k])) {
            $j = $k;
            continue;
        }
        if (not $blk.blankFinish) {
            $diags[] = diagNode(
                "warning",
                $base + $next,
                "Bullet list ends without a blank line; unexpected unindent.");
        }
        break;
    }
    $items = compactItems($items);
    def lst as doctree.Node init mk("list");
    $lst.children = $items;
    def out as list of doctree.Node init [$lst];
    for (def d in $diags) {
        $out[] = $d;
    }
    return Step{nodes: $out, next: $next};
}

# scanEnum reads an enumerator (`1.`, `a)`, `(iv)`, `#.`) at the start of a line.
func scanEnum(line as string) {
    def m as regex.Match init regex.find(ENUM_PARENS_RE, $line);
    if ($m.start == 0) {
        return EnumScan{ok: true, format: "parens", text: $m.groups[0], end: $m.end};
    }
    $m = regex.find(ENUM_RE, $line);
    if ($m.start == 0) {
        def format as string init "period";
        if ($m.groups[1] == ")") {
            $format = "rparen";
        }
        return EnumScan{ok: true, format: $format, text: $m.groups[0], end: $m.end};
    }
    return EnumScan{ok: false, format: "", text: "", end: 0};
}

# enumSequence names the numbering an enumerator belongs to: "arabic",
# "loweralpha", "upperalpha", "lowerroman", "upperroman", or "#" (auto). A list
# already under way keeps its own sequence where the text fits it; otherwise a
# lone `i` / `I` is roman and any other single letter alphabetic (docutils' rule).
func enumSequence(text as string, expected as string) {
    if ($text == "#") {
        return "#";
    }
    if ($expected != "" and inSequence($expected, $text)) {
        return $expected;
    }
    if ($text == "i") {
        return "lowerroman";
    }
    if ($text == "I") {
        return "upperroman";
    }
    for (def seq in ["arabic", "loweralpha", "upperalpha", "lowerroman", "upperroman"]) {
        if (inSequence($seq, $text)) {
            return $seq;
        }
    }
    return "";
}

func inSequence(seq as string, text as string) {
    match ($seq) {
        when "arabic" { return regex.matches('^[0-9]+$', $text); }
        when "loweralpha" { return regex.matches('^[a-z]$', $text); }
        when "upperalpha" { return regex.matches('^[A-Z]$', $text); }
        when "lowerroman" { return regex.matches('^[ivxlcdm]+$', $text); }
        when "upperroman" { return regex.matches('^[IVXLCDM]+$', $text); }
    }
    return false;
}

# enumOrdinal is the number an enumerator stands for, or -1 when it is not a
# valid one (a malformed roman numeral, a number too large to be sensible).
func enumOrdinal(seq as string, text as string) {
    match ($seq) {
        when "arabic" { if (len($text) > 9) {
            return -1;
        }
        return convert.toInt($text); }
        when "loweralpha" { return convert.toCodepoint($text) - 96; }
        when "upperalpha" { return convert.toCodepoint($text) - 64; }
        when "lowerroman", "upperroman" { return romanValue(strings.lower($text)); }
    }
    return -1;
}

func romanValue(s as string) {
    if (not regex.matches(ROMAN_RE, $s)) {
        return -1;
    }
    def values as map of string to int init {
        "i": 1,
        "v": 5,
        "x": 10,
        "l": 50,
        "c": 100,
        "d": 500,
        "m": 1000
    };
    def cs as list of string init strings.chars($s);
    def total as int init 0;
    for (def k in 0..len($cs)) {
        def v as int init $values[$cs[$k]];
        if ($k + 1 < len($cs) and $values[$cs[$k + 1]] > $v) {
            $total = $total - $v;
        } else {
            $total = $total + $v;
        }
    }
    return $total;
}

func romanText(n as int) {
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
    for (def k in 0..len($vals)) {
        while ($rest >= $vals[$k]) {
            $out[] = $syms[$k];
            $rest = $rest - $vals[$k];
        }
    }
    return strings.join($out, "");
}

# enumText writes the enumerator for an ordinal in a sequence and format ("" when
# the ordinal has no such enumerator, like the 27th letter).
func enumText(ordinal as int, seq as string, format as string) {
    def t as string init "";
    match ($seq) {
        when "#" { $t = "#"; }
        when "arabic" { $t = "{$ordinal}"; }
        when "loweralpha", "upperalpha" {
            if ($ordinal < 1 or $ordinal > 26) {
                return "";
            }
            $t = convert.fromCodepoint($ordinal + 96);
            if ($seq == "upperalpha") {
                $t = strings.upper($t);
            }
        }
        when "lowerroman" { $t = romanText($ordinal); }
        when "upperroman" { $t = strings.upper(romanText($ordinal)); }
    }
    match ($format) {
        when "parens" { return "(" + $t + ")"; }
        when "rparen" { return $t + ")"; }
    }
    return $t + ".";
}

# enumStartsList decides whether an enumerator at line i really opens a list
# item, the way docutils does: the next line must be blank, indented, the end of
# input, or the next enumerator - so a sentence that happens to start with "A."
# stays a paragraph.
func enumStartsList(lines as list of string, i as int, es as EnumScan) {
    def seq as string init enumSequence($es.text, "");
    def ord as int init 1;
    if ($seq != "#") {
        $ord = enumOrdinal($seq, $es.text);
    }
    if ($seq == "" or $ord < 0) {
        return false;
    }
    if ($i + 1 >= len($lines)) {
        return true;
    }
    def next as string init $lines[$i + 1];
    if (len($next) == 0 or indentOf($next) > 0) {
        return true;
    }
    def seqNext as string init $seq;
    if ($seq == "#") {
        $seqNext = "arabic";
    }
    def want as string init enumText($ord + 1, $seqNext, $es.format);
    if ($want != "" and strings.startsWith($next, $want)) {
        return true;
    }
    return strings.startsWith($next, enumText(0, "#", $es.format));
}

func enumList(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def count as int init $nest.nodes;
    def n as int init len($lines);
    def first as EnumScan init scanEnum($lines[$i]);
    def format as string init $first.format;
    def seq as string init enumSequence($first.text, "");
    def auto as bool init $seq == "#";
    def ord as int init 1;
    if ($auto) {
        $seq = "arabic";
    } else {
        $ord = enumOrdinal($seq, $first.text);
    }
    def start as int init $ord;
    def items as list of doctree.Node init [];
    def diags as list of doctree.Node init [];
    def j as int init $i;
    def next as int init $i;
    while (true) {
        def es as EnumScan init scanEnum($lines[$j]);
        def blk as IndentBlock init itemBlock($lines, $j, $es.end);
        $items[] = mk("item");
        $items[len($items) - 1].children = parseBlocks(
            $blk.lines,
            $base + $j,
            $col + $blk.indent,
            deeper($nest, $count),
            false);
        $items[len($items) - 1].line = $base + $j;
        $items[len($items) - 1].col = $col + 1;
        $count = addCount($count, $items[len($items) - 1]);
        $next = $blk.next;
        def k as int init skipBlank($lines, $next);
        if ($k < $n and enumContinues($lines, $k, $format, $seq, $auto, $ord)) {
            $ord = $ord + 1;
            $j = $k;
            continue;
        }
        if (not $blk.blankFinish) {
            $diags[] = diagNode(
                "warning",
                $base + $next,
                "Enumerated list ends without a blank line; unexpected unindent.");
        }
        break;
    }
    $items = compactItems($items);
    def lst as doctree.Node init mk("list");
    $lst.children = $items;
    $lst.ordered = true;
    def attrs as map of string to string init {};
    if ($start != 1) {
        $attrs["start"] = "{$start}";
    }
    def et as string init enumTypeAttr($seq);
    if ($et != "1") {
        $attrs["enumtype"] = $et;
    }
    $lst.attrs = $attrs;
    def out as list of doctree.Node init [$lst];
    for (def d in $diags) {
        $out[] = $d;
    }
    return Step{nodes: $out, next: $next};
}

# enumContinues says whether line k holds the next item of an enumerated list:
# the same format, the same sequence (or `#`, in an auto list only `#`), the next
# ordinal, and a valid item by enumStartsList's test.
func enumContinues(
    lines as list of string,
    k as int,
    format as string,
    seq as string,
    auto as bool,
    ord as int) {
    def es as EnumScan init scanEnum($lines[$k]);
    if (not $es.ok or $es.format != $format) {
        return false;
    }
    def s as string init enumSequence($es.text, $seq);
    if ($s == "#") {
        return enumStartsList($lines, $k, $es);
    }
    if ($auto or $s != $seq or enumOrdinal($s, $es.text) != $ord + 1) {
        return false;
    }
    return enumStartsList($lines, $k, $es);
}

func enumTypeAttr(seq as string) {
    match ($seq) {
        when "loweralpha" { return "a"; }
        when "upperalpha" { return "A"; }
        when "lowerroman" { return "i"; }
        when "upperroman" { return "I"; }
    }
    return "1";
}

# compactItems drops the paragraph wrapper from the items of a simple list (every
# item one paragraph, optionally followed by a compact nested list), so the HTML
# reads `<li>text</li>` the way docutils writes a simple list. A substitution
# definition or a diagnostic beside the paragraph leaves nothing in the tree, so
# it does not count. It edits the list in place: call it as
# `$items = compactItems($items);`.
func compactItems(items as list of doctree.Node) { # lint-disable: L205
    for (def item in $items) {
        if (not isSimpleItem($item)) {
            return $items;
        }
    }
    for (def k in 0..len($items)) {
        $items[$k].children = unwrapParas($items[$k].children);
    }
    return $items;
}

# unwrapParas is a body with each paragraph replaced by its content.
func unwrapParas(kids as list of doctree.Node) as list of doctree.Node {
    def out as list of doctree.Node init [];
    for (def c in $kids) {
        if ($c.kind == "paragraph") {
            $out = lists.concat($out, $c.children);
        } else {
            $out[] = $c;
        }
    }
    return $out;
}

# leavesNothing reports whether a node read into a body leaves nothing in the
# tree: a substitution definition or a diagnostic.
func leavesNothing(kind as string) as bool {
    return $kind == "rst_subst" or $kind == "rst_diag";
}

func isSimpleItem(item as doctree.Node) {
    def kids as list of doctree.Node init [];
    for (def c in $item.children) {
        if (not leavesNothing($c.kind)) {
            $kids[] = $c;
        }
    }
    def n as int init len($kids);
    if ($n == 0) {
        return true;
    }
    if ($kids[0].kind != "paragraph" or len($kids[0].attrs) > 0) {
        # A paragraph with a class (`.. class::`) keeps it.
        return false;
    }
    if ($n == 1) {
        return true;
    }
    return $n == 2 and $kids[1].kind == "list" and isCompactList($kids[1]);
}

# isCompactList is true for a list compactItems already unwrapped: no item holds
# a paragraph.
func isCompactList(lst as doctree.Node) {
    for (def item in $lst.children) {
        for (def c in $item.children) {
            if ($c.kind == "paragraph") {
                return false;
            }
        }
    }
    return true;
}

# compactDescs is compactItems for the children of a definition / field / option
# list: when every definition is a single paragraph, the paragraphs are
# unwrapped. Call it as `$kids = compactDescs($kids);`.
func compactDescs(kids as list of doctree.Node) { # lint-disable: L205
    for (def c in $kids) {
        if ($c.kind != "def_desc") {
            continue;
        }
        def paras as int init 0;
        for (def x in $c.children) {
            if ($x.kind == "paragraph" and len($x.attrs) == 0) {
                $paras = $paras + 1;
            } elseif (not leavesNothing($x.kind)) {
                return $kids;
            }
        }
        if ($paras != 1) {
            return $kids;
        }
    }
    for (def k in 0..len($kids)) {
        if ($kids[$k].kind == "def_desc") {
            $kids[$k].children = unwrapParas($kids[$k].children);
        }
    }
    return $kids;
}

# --- field lists and option lists -------------------------------------

# scanField reads a field marker `:name:` at the start of a line: the name may
# hold escaped colons and colons not followed by a space or a backtick, and must
# not start with a space or end with one.
func scanField(line as string) {
    if (len($line) < 3 or $line[0..1] != ":") {
        return FieldScan{ok: false, name: "", end: 0};
    }
    def cs as list of string init strings.chars($line);
    if ($cs[1] == " " or $cs[1] == ":") {
        return FieldScan{ok: false, name: "", end: 0};
    }
    def n as int init len($cs);
    def k as int init 1;
    while ($k < $n) {
        def c as string init $cs[$k];
        if ($c == "\\") {
            $k = $k + 2;
            continue;
        }
        if ($c == ":" and $k + 1 < $n and $cs[$k + 1] == "`") {
            # `:role:`text`` opens interpreted text, not a field.
            return FieldScan{ok: false, name: "", end: 0};
        }
        if ($c == ":" and $cs[$k - 1] != " " and ($k + 1 == $n or $cs[$k + 1] == " ")) {
            def end as int init $k + 1;
            while ($end < $n and $cs[$end] == " ") {
                $end = $end + 1;
            }
            return FieldScan{ok: true, name: strings.join($cs[1..$k], ""), end: $end};
        }
        $k = $k + 1;
    }
    return FieldScan{ok: false, name: "", end: 0};
}

func fieldList(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def count as int init $nest.nodes;
    def n as int init len($lines);
    def kids as list of doctree.Node init [];
    def j as int init $i;
    def next as int init $i;
    while (true) {
        def fs as FieldScan init scanField($lines[$j]);
        $kids[] = placed(
            withChildren("def_term", inlineNodes($fs.name, $base + $j, $count)),
            $base + $j,
            $col + 1);
        $count = addCount($count, $kids[len($kids) - 1]);
        def blk as IndentBlock init indentedBlock($lines, $j, $fs.end);
        $kids[] = mk("def_desc");
        $kids[len($kids) - 1].children = parseBlocks(
            $blk.lines,
            $base + $j,
            $col + $blk.indent,
            deeper($nest, $count),
            false);
        def fpos as list of int init bodyPos($blk, $base + $j, $col);
        $kids[len($kids) - 1].line = $fpos[0];
        $kids[len($kids) - 1].col = $fpos[1];
        $count = addCount($count, $kids[len($kids) - 1]);
        $next = $blk.next;
        def k as int init skipBlank($lines, $next);
        if ($k < $n and scanField($lines[$k]).ok) {
            $j = $k;
            continue;
        }
        if (not $blk.blankFinish) {
            $kids[] = diagNode(
                "warning",
                $base + $next,
                "Field list ends without a blank line; unexpected unindent.");
        }
        break;
    }
    $kids = compactDescs($kids);
    def dl as doctree.Node init mk("definition_list");
    $dl.children = $kids;
    $dl.attrs = {"class": "field-list"};
    return oneStep($dl, $next);
}

# optionMatch matches an option-list item line: one or more options joined by
# ", ", then the description after two or more spaces, or nothing (the
# description is then the indented block below).
func optionMatch(line as string) {
    return regex.find('^(' + OPTION_RE + '(?:, ' + OPTION_RE + ')*)(?:  +(.*))?$', $line);
}

func optionStart(lines as list of string, i as int) {
    def first as string init $lines[$i][0..1];
    if (not ($first == "-" or $first == "/" or $first == "+")) {
        return false;
    }
    def m as regex.Match init optionMatch($lines[$i]);
    if ($m.start != 0) {
        return false;
    }
    if ($m.groups[1] != "") {
        return true;
    }
    return $i + 1 < len($lines) and len($lines[$i + 1]) > 0 and indentOf($lines[$i + 1]) > 0;
}

func optionList(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def count as int init $nest.nodes;
    def n as int init len($lines);
    def kids as list of doctree.Node init [];
    def j as int init $i;
    def next as int init $i;
    while (true) {
        def m as regex.Match init optionMatch($lines[$j]);
        $kids[] = placed(optionTerm($m.groups[0], $count), $base + $j, $col + 1);
        $count = addCount($count, $kids[len($kids) - 1]);
        def cut as int init len($lines[$j]) - len($m.groups[1]);
        def blk as IndentBlock init indentedBlock($lines, $j, $cut);
        $kids[] = mk("def_desc");
        $kids[len($kids) - 1].children = parseBlocks(
            $blk.lines,
            $base + $j,
            $col + $blk.indent,
            deeper($nest, $count),
            false);
        def opos as list of int init bodyPos($blk, $base + $j, $col);
        $kids[len($kids) - 1].line = $opos[0];
        $kids[len($kids) - 1].col = $opos[1];
        $count = addCount($count, $kids[len($kids) - 1]);
        $next = $blk.next;
        def k as int init skipBlank($lines, $next);
        if ($k < $n and optionStart($lines, $k)) {
            $j = $k;
            continue;
        }
        if (not $blk.blankFinish) {
            $kids[] = diagNode(
                "warning",
                $base + $next,
                "Option list ends without a blank line; unexpected unindent.");
        }
        break;
    }
    $kids = compactDescs($kids);
    def dl as doctree.Node init mk("definition_list");
    $dl.children = $kids;
    $dl.attrs = {"class": "option-list"};
    return oneStep($dl, $next);
}

# optionTerm is the `def_term` of an option-list item: each option as a code span
# with class "option", separated by ", ".
func optionTerm(group as string, count as int) {
    def kids as list of doctree.Node init [];
    for (def opt in strings.split($group, ", ")) {
        addNodes($count, len($kids));
        if (len($kids) > 0) {
            $kids[] = textOf(", ");
        }
        def c as doctree.Node init mk("codespan");
        $c.text = $opt;
        $c.attrs = {"class": "option"};
        $kids[] = $c;
    }
    return withChildren("def_term", $kids);
}

# --- line blocks and doctest blocks -------------------------------------

# lineBlock reads `| ` lines (and their indented continuation lines) into a
# `line_block`; a line indented further than its neighbours nests a block.
func lineBlock(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def n as int init len($lines);
    def entries as list of LineEntry init [];
    def j as int init $i;
    def prevIndent as int init 0;
    while ($j < $n) {
        def line as string init $lines[$j];
        # Each entry becomes a line.
        addNodes($nest.nodes, len($entries));
        if (regex.matches(LINE_BLOCK_RE, $line)) {
            def rest as string init $line[1..];
            if (len($rest) == 0) {
                $entries[] = LineEntry{indent: $prevIndent, parts: [""], line: $base + $j};
            } else {
                def sp as int init indentOf($rest);
                $prevIndent = $sp - 1;
                $entries[] = LineEntry{
                    indent: $prevIndent,
                    parts: [$rest[$sp..]],
                    line: $base + $j
                };
            }
        } elseif (len($line) > 0 and indentOf($line) > 0 and len($entries) > 0) {
            $entries[len($entries) - 1].parts[] = strings.trim($line);
        } else {
            break;
        }
        $j = $j + 1;
    }
    def minIndent as int init $entries[0].indent;
    for (def e in $entries) {
        if ($e.indent < $minIndent) {
            $minIndent = $e.indent;
        }
    }
    def lb as LineBuild init buildLines($entries, 0, $minIndent, $col, $nest);
    if ($j < $n and len($lines[$j]) > 0) {
        return Step{
            nodes: [
                $lb.node,
                diagNode("warning", $base + $j, "Line block ends without a blank line.")
            ],
            next: $j
        };
    }
    return oneStep($lb.node, $j);
}

func buildLines(
    entries as list of LineEntry,
    start as int,
    indent as int,
    col as int,
    nest as Nest) {
    def count as int init $nest.nodes;
    if ($nest.depth > MAX_DEPTH) {
        rstLimit("document nests too deep (over {MAX_DEPTH} levels)");
    }
    def kids as list of doctree.Node init [];
    def k as int init $start;
    while ($k < len($entries) and $entries[$k].indent >= $indent) {
        def e as LineEntry init $entries[$k];
        if ($e.indent > $indent) {
            def inner as LineBuild init buildLines(
                $entries,
                $k,
                $e.indent,
                $col,
                deeper($nest, $count));
            $kids[] = $inner.node;
            $count = addCount($count, $kids[len($kids) - 1]);
            $k = $inner.next;
            continue;
        }
        # A line starts at its `|`.
        $kids[] = placed(
            withChildren("line", inlineNodes(strings.join($e.parts, " "), $e.line, $count)),
            $e.line,
            $col + 1);
        $count = addCount($count, $kids[len($kids) - 1]);
        $k = $k + 1;
    }
    def lb as doctree.Node init mk("line_block");
    $lb.children = $kids;
    $lb.line = $entries[$start].line;
    $lb.col = $col + 1;
    return LineBuild{node: $lb, next: $k};
}

func doctestBlock(lines as list of string, i as int) {
    def j as int init $i;
    while ($j < len($lines) and len($lines[$j]) > 0) {
        $j = $j + 1;
    }
    def code as doctree.Node init mk("code");
    $code.text = strings.join($lines[$i..$j], "\n");
    $code.lang = "pycon";
    $code.attrs = {"class": "doctest-block"};
    return oneStep($code, $j);
}

# --- explicit markup ------------------------------------------------------

# explicitBlock reads a `..` block: a hyperlink target, a footnote, a citation,
# a substitution definition, a directive, or else a comment (dropped).
func explicitBlock(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def line as string init $lines[$i];
    if ($line == "..") {
        if ($i + 1 >= len($lines) or len($lines[$i + 1]) == 0) {
            return noStep($i + 1);
        }
        return noStep(indentedBlock($lines, $i, 2).next);
    }
    def blk as IndentBlock init indentedBlock($lines, $i, 3);
    if (regex.matches(TARGET_RE, $line)) {
        def t as doctree.Node init targetNode(strings.join($blk.lines, " "), $base + $i);
        if ($t.kind == "rst_target") {
            return oneStep($t, $blk.next);
        }
        return noStep($blk.next);
    }
    def fm as regex.Match init regex.find(FOOTNOTE_DEF_RE, $line);
    if ($fm.start == 0 and regex.matches(NOTE_LABEL_RE, $fm.groups[0])) {
        return noteBlock($lines, $i, $base, $col, $nest, $fm);
    }
    def sm as regex.Match init regex.find(SUBST_DEF_RE, $line);
    if ($sm.start == 0) {
        return substBlock($lines, $i, $base, $sm, $blk, $nest);
    }
    def m as regex.Match init regex.find(DIRECTIVE_RE, $line);
    if ($m.start == 0) {
        # A directive's content lines (after its first) sit at this column.
        $blk.col = $col + $blk.restIndent;
        return directiveBlock($lines, $i, $blk, $m, $base, $nest);
    }
    return noStep($blk.next);
}

# parseTarget splits a target block's text (`_name: uri`, `` _`a: b`: uri ``,
# `__: uri`) into its name and the rest. A name holds escaped colons, or any
# colon when it is quoted in backticks.
func parseTarget(s as string) {
    def bad as TargetScan init TargetScan{ok: false, anon: false, name: "", rest: ""};
    if (strings.startsWith($s, "__:")) {
        return TargetScan{ok: true, anon: true, name: "", rest: $s[3..]};
    }
    if (strings.startsWith($s, "_`")) {
        def close as int init strings.indexOf($s, "`:", 2);
        if ($close <= 2) {
            return $bad;
        }
        return TargetScan{ok: true, anon: false, name: $s[2..$close], rest: $s[$close + 2..]};
    }
    def cs as list of string init strings.chars($s);
    def k as int init 1;
    while ($k < len($cs)) {
        if ($cs[$k] == "\\") {
            $k = $k + 2;
            continue;
        }
        if ($cs[$k] == ":" and ($k + 1 == len($cs) or $cs[$k + 1] == " ")) {
            break;
        }
        $k = $k + 1;
    }
    if ($k >= len($cs) or $k == 1) {
        return $bad;
    }
    return TargetScan{ok: true, anon: false, name: unescapeChars($cs[1..$k]), rest: $s[$k + 1..]};
}

# targetNode builds the rst_target placeholder for a target block's text, or a
# plain "text" node when the text is not a well-formed target (it is then a
# comment). The URI's whitespace is removed, so a long one may wrap; a refname
# ending in `_` makes the target indirect, and no URI at all makes it internal.
func targetNode(s as string, line as int) {
    def ts as TargetScan init parseTarget(strings.trim($s));
    if (not $ts.ok) {
        return mk("text");
    }
    def rest as string init strings.trim($ts.rest);
    def t as doctree.Node init mk("rst_target");
    $t.text = normName($ts.name);
    $t.title = $ts.name;
    $t.level = $line;
    if ($rest == "") {
        if ($ts.anon) {
            return mk("text");
        }
        $t.lang = "internal";
        return $t;
    }
    def indirect as bool init strings.endsWith($rest, "_") and
        not strings.endsWith($rest, "\\_") and
        (strings.startsWith($rest, "`") or not regex.matches('\s', $rest));
    if ($indirect) {
        $t.lang = "indirect";
        $t.url = normName(stripTicks($rest[..len($rest) - 1]));
    } else {
        $t.lang = "external";
        $t.url = unescapeText(regex.replace('\s+', $rest, ""));
    }
    if ($ts.anon) {
        $t.lang = "anon_" + $t.lang;
    }
    return $t;
}

# noteBlock reads a footnote (`.. [1]`, `.. [#]`, `.. [#name]`, `.. [*]`) or a
# citation (`.. [name]`) and its body. Labels and numbers are settled by the
# reference pass; the parser records what kind of label was written.
func noteBlock(
    lines as list of string,
    i as int,
    base as int,
    col as int,
    nest as Nest,
    m as regex.Match) {
    def label as string init $m.groups[0];
    def kind as string init "citation";
    def name as string init $label;
    if (regex.matches('^[0-9]+$', $label)) {
        $kind = "manual";
    } elseif ($label == "#") {
        $kind = "auto";
    } elseif ($label == "*") {
        $kind = "symbol";
    } elseif (strings.startsWith($label, "#")) {
        $kind = "autolabel";
        $name = $label[1..];
    }
    def blk as IndentBlock init indentedBlock($lines, $i, $m.end);
    def node as doctree.Node init withChildren(
        "footnote",
        parseBlocks($blk.lines, $base + $i, $col + $blk.indent, deeper($nest, $nest.nodes), false));
    if ($kind == "citation") {
        $node.kind = "citation";
    }
    $node.line = $base + $i;
    $node.col = $col + 1;
    $node.attrs = {"rst-kind": $kind, "rst-name": $name};
    return oneStep($node, $blk.next);
}

# directiveBody splits a directive's lines after its first one into the leading
# `:name: value` option lines, each with the lines indented under it, and the
# content after them.
func directiveBody(rest as list of string) {
    def opts as map of string to string init {};
    def problem as string init "";
    def n as int init len($rest);
    def k as int init 0;
    while ($k < $n) {
        def m as regex.Match init regex.find(OPTION_LINE_RE, $rest[$k]);
        if ($m.start != 0) {
            break;
        }
        def name as string init strings.lower($m.groups[0]);
        def value as list of string init [strings.trim($m.groups[1])];
        $k = $k + 1;
        while ($k < $n and indentOf($rest[$k]) > 0) {
            $value[] = strings.trim($rest[$k]);
            $k = $k + 1;
        }
        # The rows of a CSV header keep their lines.
        def sep as string init " ";
        if ($name == "header") {
            $sep = "\n";
        }
        if (maps.has($opts, $name) and $problem == "") {
            $problem = "duplicate option \"" + $name + "\"";
        }
        $opts[$name] = strings.trim(strings.join($value, $sep));
    }
    return DirectiveBody{options: $opts, content: $rest[$k..], start: $k, problem: $problem};
}

# A directive's argument, and the first line after it.
def struct Argument {
    text as string,
    next as int
};

# splitArgument reads a directive's argument: `first`, and the lines of `rest`
# up to a blank or an option line.
func splitArgument(first as string, rest as list of string) as Argument {
    def parts as list of string init [];
    if ($first != "") {
        $parts[] = $first;
    }
    def k as int init 0;
    while ($k < len($rest) and len($rest[$k]) > 0 and
        regex.find(OPTION_LINE_RE, $rest[$k]).start != 0) {
        $parts[] = strings.trim($rest[$k]);
        $k = $k + 1;
    }
    return Argument{text: strings.join($parts, " "), next: $k};
}

func joinNonBlank(first as string, rest as list of string) {
    def parts as list of string init [];
    if ($first != "") {
        $parts[] = $first;
    }
    for (def l in $rest) {
        if (len($l) > 0) {
            $parts[] = strings.trim($l);
        }
    }
    return strings.join($parts, " ");
}

# substBlock reads a substitution definition, `.. |name| directive:: ...`. The
# directives a substitution can use here are `replace` (inline text), `unicode`
# (characters by code point) and `image`.
func substBlock(
    lines as list of string,
    i as int,
    base as int,
    m as regex.Match,
    blk as IndentBlock,
    nest as Nest) {
    def name as string init $m.groups[0];
    def directive as string init strings.lower($m.groups[1]);
    def line as int init $base + $i;
    def first as string init strings.trim($lines[$i][$m.end..]);
    def arg as Argument init splitArgument($first, $blk.lines[1..]);
    def body as DirectiveBody init directiveBody($blk.lines[1 + $arg.next..]);
    def kids as list of doctree.Node init [];
    match ($directive) {
        when "replace" {
            def text as string init joinNonBlank($first, $blk.lines[1..]);
            if ($text == "") {
                return oneStep(
                    diagNode(
                        "error",
                        $line,
                        "Substitution definition \"" + $name + "\" empty or invalid."),
                    $blk.next);
            }
            $kids = inlineNodes($text, $line, $nest.nodes);
        }
        when "unicode" { $kids = [textOf(unicodeText(joinNonBlank($arg.text, $body.content)))]; }
        when "image" {
            def problem as string init imageOptionProblem("image", $body.options, ALIGN_V);
            if ($body.problem != "") {
                $problem = "The \"image\" directive has a " + $body.problem + ".";
            } elseif (anyText($body.content)) {
                $problem = "The \"image\" directive takes no content.";
            }
            if ($problem != "") {
                return oneStep(diagNode("error", $line, $problem), $blk.next);
            }
            $kids = [substImage($name, $arg.text, $body.options, $line)];
        }
        else {
            return oneStep(
                diagNode(
                    "error",
                    $line,
                    "Substitution definition \"" + $name + "\" uses the unsupported directive \"" +
                        $directive + "\"."),
                $blk.next);
        }
    }
    def s as doctree.Node init withChildren("rst_subst", $kids);
    $s.text = $name;
    $s.level = $line;
    return oneStep($s, $blk.next);
}

# substImage is the image a substitution stands for, linked when it has a
# `:target:` (a URI, or a reference name ending in `_`).
func substImage(name as string, uri as string, opts as map of string to string, line as int) {
    def img as doctree.Node init mk("image");
    $img.url = regex.replace('\s+', $uri, "");
    $img.text = $name;
    if (maps.has($opts, "alt")) {
        $img.text = $opts["alt"];
    }
    def attrs as map of string to string init {};
    for (def k in ["width", "height", "class"]) {
        if (maps.has($opts, $k)) {
            $attrs[$k] = $opts[$k];
        }
    }
    $img.attrs = $attrs;
    if (not maps.has($opts, "target")) {
        return $img;
    }
    def target as string init $opts["target"];
    if (strings.endsWith($target, "_")) {
        def ref as string init normName(stripTicks($target[..len($target) - 1]));
        def r as doctree.Node init refNode("named", $ref, "", [$img], $target);
        $r.level = $line;
        return $r;
    }
    return linkNode(regex.replace('\s+', $target, ""), [$img]);
}

# unicodeText is the text of a `unicode` substitution: each code given as
# `U+00A9`, `0xA9`, `xA9`, `\xA9`, `uA9`, `\uA9`, `&#xA9;` or `&#169;` becomes
# that character, other words stand for themselves, spaces are dropped, and `..`
# starts a comment.
func unicodeText(s as string) {
    def out as list of string init [];
    for (def tok in regex.split('\s+', strings.trim($s))) {
        if ($tok == "..") {
            break;
        }
        $out[] = unicodeToken($tok);
    }
    return strings.join($out, "");
}

func unicodeToken(tok as string) {
    def code as int init -1;
    def hm as regex.Match init regex.find('^(?:0x|x|\\x|U\+|u|\\u|&#x)([0-9a-fA-F]+);?$', $tok);
    if ($hm.start == 0 and len($hm.groups[0]) <= 6) {
        $code = convert.toInt($hm.groups[0], 16);
    }
    def dm as regex.Match init regex.find('^(?:&#)?([0-9]{1,7});?$', $tok);
    if ($code < 0 and $dm.start == 0) {
        $code = convert.toInt($dm.groups[0]);
    }
    if ($code < 0 or $code > 1114111 or ($code >= 55296 and $code <= 57343)) {
        return $tok;
    }
    return convert.fromCodepoint($code);
}

# unknownDirective reports a directive this module does not implement and keeps
# its source as a literal block, so no content silently disappears.
func unknownDirective(lines as list of string, i as int, next as int, name as string, base as int) {
    def code as doctree.Node init mk("code");
    $code.text = strings.join($lines[$i..$next], "\n");
    $code.attrs = {"class": "literal-block"};
    return Step{
        nodes: [diagNode("error", $base + $i, "Unknown directive type \"" + $name + "\"."), $code],
        next: $next
    };
}

# --- whole-document transforms ------------------------------------------

# firstContent is the index of the first node at or after k that is not a
# diagnostic placeholder, or -1.
func firstContent(kids as list of doctree.Node, k as int) {
    for (def j in $k..len($kids)) {
        if (not isPlaceholder($kids[$j].kind)) {
            return $j;
        }
    }
    return -1;
}

func countDepth(kids as list of doctree.Node, depth as int) {
    def c as int init 0;
    for (def k in $kids) {
        if ($k.kind == "heading" and $k.level == $depth) {
            $c = $c + 1;
        }
    }
    return $c;
}

# promote applies the whole-document transforms to the top-level blocks: the
# document title and subtitle, heading levels from section depths, heading ids,
# and the docinfo field list. It edits the list in place: call it as
# `$kids = promote($kids, $opts);`.
func promote(kids as list of doctree.Node, opts as Options) { # lint-disable: L205
    def t as int init -1;
    def s as int init -1;
    if (not $opts.noTitlePromotion) {
        def f as int init firstContent($kids, 0);
        if ($f >= 0 and $kids[$f].kind == "heading" and $kids[$f].level == 1 and
            countDepth($kids, 1) == 1) {
            $t = $f;
            def g as int init firstContent($kids, $t + 1);
            if ($g >= 0 and $kids[$g].kind == "heading" and $kids[$g].level == 2 and
                countDepth($kids, 2) == 1) {
                $s = $g;
            }
        }
    }
    def offset as int init $opts.initialHeadingLevel - 1;
    def shift as int init 0;
    if ($s >= 0) {
        $shift = 1;
    }
    def ids as map of string to bool init {};
    def nextSuffix as map of string to int init {};
    # The line of the first section too deep for a heading level.
    def clamped as int init 0;
    for (def k in 0..len($kids)) {
        if ($kids[$k].kind != "heading") {
            continue;
        }
        # The slug of the title as docutils names it: without the text of a
        # diagnostic placeholder (a problematic start-string is its own text).
        def name as string init "";
        if (hasDiag($kids[$k])) {
            $name = doctree.text(stripDiags($kids[$k]));
        } else {
            $name = doctree.text($kids[$k]);
        }
        def slug as string init slugOf($name);
        def id as string init $slug;
        if (maps.has($ids, $slug)) {
            # The next suffix to try per slug keeps repeated titles linear.
            def n as int init 2;
            if (maps.has($nextSuffix, $slug)) {
                $n = $nextSuffix[$slug];
            }
            while (maps.has($ids, "{$slug}-{$n}")) {
                $n = $n + 1;
            }
            $id = "{$slug}-{$n}";
            $nextSuffix[$slug] = $n + 1;
        }
        $ids[$id] = true;
        if ($k == $s) {
            $kids[$k].kind = "paragraph";
            $kids[$k].level = 0;
            $kids[$k].attrs["class"] = strings.trim("subtitle " + attrOf($kids[$k], "class"));
            $kids[$k].attrs["id"] = $id;
            continue;
        }
        def lvl as int init $kids[$k].level - $shift + $offset;
        if ($k == $t) {
            $lvl = 1 + $offset;
            $kids[$k].attrs["class"] = strings.trim("title " + attrOf($kids[$k], "class"));
        }
        if ($lvl > 6) {
            if ($clamped == 0) {
                $clamped = $kids[$k].line;
            }
            $lvl = 6;
        }
        $kids[$k].level = $lvl;
        $kids[$k].attrs["id"] = $id;
    }
    if ($clamped > 0) {
        $kids[] = diagNode(
            "warning",
            $clamped,
            "Sections nest deeper than 6 heading levels; deeper ones render at level 6.");
    }
    $kids = docinfoPass($kids, $t, $s);
    return $kids;
}

# docinfoPass turns the field list that opens the document (after any title and
# subtitle) into the bibliographic docinfo; its `dedication` and `abstract`
# fields become topics after it, as docutils does. Call it as
# `$kids = docinfoPass($kids, ...);`.
func docinfoPass(kids as list of doctree.Node, t as int, s as int) { # lint-disable: L205
    def after as int init 0;
    if ($s >= 0) {
        $after = $s + 1;
    } elseif ($t >= 0) {
        $after = $t + 1;
    }
    def f as int init firstContent($kids, $after);
    if ($f < 0 or not isFieldList($kids[$f])) {
        return $kids;
    }
    def fields as list of doctree.Node init [];
    def topics as list of doctree.Node init [];
    def k as int init 0;
    while ($k + 1 < len($kids[$f].children)) {
        def name as string init strings.trim(doctree.text($kids[$f].children[$k]));
        if (lists.contains(DOCINFO_TOPICS, strings.lower($name))) {
            def topic as doctree.Node init withChildren(
                "topic",
                descBlocks($kids[$f].children[$k + 1]));
            $topic.title = $name;
            $topic.attrs = {"class": strings.lower($name)};
            $topics[] = $topic;
        } else {
            $fields[] = $kids[$f].children[$k];
            $fields[] = $kids[$f].children[$k + 1];
        }
        $k = $k + 2;
    }
    if ($k < len($kids[$f].children)) {
        # The diagnostic of a list that ends without a blank line.
        if (len($fields) > 0) {
            $fields[] = $kids[$f].children[$k];
        } else {
            $topics[] = $kids[$f].children[$k];
        }
    }
    $kids[$f].children = $fields;
    $kids[$f].attrs = {"class": "docinfo"};
    if (len($topics) == 0) {
        return $kids;
    }
    # Rare: the topics go right after the docinfo, so the list is rebuilt once.
    def out as list of doctree.Node init [];
    for (def j in 0..len($kids)) {
        if ($j != $f or len($fields) > 0) {
            $out[] = $kids[$j];
        }
        if ($j == $f) {
            for (def tp in $topics) {
                $out[] = $tp;
            }
        }
    }
    return $out;
}

func isFieldList(n as doctree.Node) {
    return $n.kind == "definition_list" and maps.has($n.attrs, "class") and
        $n.attrs["class"] == "field-list";
}

# descBlocks returns a definition's content as blocks: a compacted definition
# (inline children) is wrapped back into a paragraph.
func descBlocks(desc as doctree.Node) {
    for (def c in $desc.children) {
        if (isBlockNode($c)) {
            return $desc.children;
        }
    }
    return [withChildren("paragraph", $desc.children)];
}

func isBlockNode(n as doctree.Node) {
    return lists.contains(
        [
            "paragraph",
            "code",
            "list",
            "quote",
            "definition_list",
            "line_block",
            "table",
            "thematic_break",
            "heading",
            "topic",
            "admonition",
            "container",
            "figure",
            "rubric",
            "html_block",
            "math",
            "toc"
        ],
        $n.kind);
}

# slugOf makes an HTML id from a title the way docutils does: lowercase, runs of
# anything but a-z and 0-9 become one hyphen, and leading non-letters go.
func slugOf(title as string) {
    def s as string init regex.replace('[^a-z0-9]+', strings.lower($title), "-");
    $s = regex.replace('^[^a-z]+', $s, "");
    $s = regex.replace('-+$', $s, "");
    if ($s == "") {
        return "section";
    }
    return $s;
}

# gatherDiags collects the diagnostic placeholders under a node, in document
# order. Leaves are checked in place rather than visited with a call.
func gatherDiags(n as doctree.Node) {
    def out as list of Diagnostic init [];
    for (def k in 0..len($n.children)) {
        if ($n.children[$k].kind == "rst_diag") {
            $out[] = Diagnostic{
                severity: $n.children[$k].lang,
                line: $n.children[$k].level,
                message: $n.children[$k].text
            };
        } elseif (len($n.children[$k].children) > 0) {
            for (def d in gatherDiags($n.children[$k])) {
                $out[] = $d;
            }
        }
    }
    return $out;
}

# hasDiag is true when a diagnostic placeholder sits anywhere under a node.
func hasDiag(n as doctree.Node) {
    for (def c in $n.children) {
        if ($c.kind == "rst_diag" or (len($c.children) > 0 and hasDiag($c))) {
            return true;
        }
    }
    return false;
}

# stripDiags returns a copy of the node with every diagnostic placeholder
# removed. Only the paths that lead to a placeholder are rebuilt; the parameter
# is never written, so it is borrowed rather than copied.
func stripDiags(n as doctree.Node) {
    def kids as list of doctree.Node init [];
    for (def k in 0..len($n.children)) {
        if ($n.children[$k].kind == "rst_diag") {
            continue;
        }
        if (hasDiag($n.children[$k])) {
            $kids[] = stripDiags($n.children[$k]);
        } else {
            $kids[] = $n.children[$k];
        }
    }
    return doctree.Node{
        kind: $n.kind,
        level: $n.level,
        text: $n.text,
        lang: $n.lang,
        ordered: $n.ordered,
        url: $n.url,
        title: $n.title,
        align: $n.align,
        attrs: $n.attrs,
        children: $kids,
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
}

# countNodes counts a node and everything under it, recursing only into the
# children that have children of their own.
func countNodes(n as doctree.Node) {
    def total as int init 1 + len($n.children);
    for (def k in 0..len($n.children)) {
        if (len($n.children[$k].children) > 0) {
            $total = $total + countNodes($n.children[$k]) - 1;
        }
    }
    return $total;
}

# defaultOptions is the default Options value: lenient, raw HTML escaped,
# headings from level 1, title promotion on.
func defaultOptions() {
    def o as Options;
    return $o;
}

# parseTop parses the whole document and applies the document transforms.
func parseTop(src as string, opts as Options) {
    def kids as list of doctree.Node init parseBlocks(
        normalize($src),
        1,
        0,
        Nest{depth: 0, nodes: 0},
        true);
    $kids = promote($kids, $opts);
    if (hasKind($kids, "rst_contents")) {
        $kids = contentsPass($kids);
    }
    return $kids;
}

# sortDiags orders diagnostics by line, keeping the order of those on the same
# line: the sort key holds the line, then the index.
func sortDiags(ds as list of Diagnostic) {
    if (len($ds) < 2) {
        return $ds;
    }
    def keys as list of int init [];
    for (def k in 0..len($ds)) {
        $keys[] = $ds[$k].line * SORT_STRIDE + $k;
    }
    def out as list of Diagnostic init [];
    for (def key in lists.sort($keys)) {
        $out[] = $ds[$key % SORT_STRIDE];
    }
    return $out;
}

# More diagnostics than a document can have, and small enough that a line
# number times it is an int.
def const SORT_STRIDE as int init 4294967296;

# run parses a document, resolves its references, and collects its
# diagnostics.
func run(src as string, opts as Options) {
    if ($opts.initialHeadingLevel < 1 or $opts.initialHeadingLevel > 6) {
        rstFail("initialHeadingLevel must be 1-6, got {$opts.initialHeadingLevel}");
    }
    def doc as doctree.Node init mk("document");
    $doc.children = parseTop($src, $opts);
    def refs as Refs init newRefs();
    $refs = seedIds($refs, $doc);
    $refs = collect($refs, $doc, "");
    if ($refs.count > 0) {
        $refs = finishRefs($refs);
        checkExpansion($doc, $refs);
        $doc.children = resolveKids($doc.children, $refs, 0, "");
    }
    def diags as list of Diagnostic init $refs.diags;
    for (def d in gatherDiags($doc)) {
        $diags[] = $d;
    }
    $diags = sortDiags($diags);
    if (len($diags) > 0) {
        $doc = stripDiags($doc);
    }
    if (countNodes($doc) > MAX_NODES) {
        rstLimit("document too large (over {MAX_NODES} nodes)");
    }
    $doc.meta = docMeta($doc);
    if ($opts.strict and len($diags) > 0) {
        rstFail("line {$diags[0].line}: {$diags[0].message}");
    }
    return Result{doc: $doc, diags: $diags};
}

/**
 * Parse reStructuredText into a document tree: a `doctree.Node` whose `typeOf`
 * is `"document"`, walked with `doctree.findAll` / `doctree.text` and friends
 * and rendered with `doctree.render` / `doctree.renderPdf`. Problems in the
 * markup are recovered from (see `check`); a document that nests too deep or is
 * too large is a catchable kind `"limit"` error.
 * @param src {string} the rST source
 * @param opts? {Options} the parse options; left out, the defaults (recovering, title
 *   promotion on)
 * @return {doctree.Node} the document root node
 * @throws {Error} kind `"rst"` on the first problem when `opts.strict` is set,
 *   or for an `initialHeadingLevel` outside 1-6
 */
export func parse(src as string, opts? as Options) as doctree.Node {
    return run($src, $opts).doc;
}

/**
 * Parse reStructuredText with explicit options and keep its problems: the
 * document `parse` returns and the diagnostics `check` would list for the
 * same options, from one parse.
 * @param src {string} the rST source
 * @param opts? {Options} the parse options (`Options{}` when left out)
 * @return {Result} the document and its diagnostics
 * @throws {Error} kind `"rst"` on the first problem when `opts.strict` is set
 */
export func parseChecked(src as string, opts? as Options) as Result {
    return run($src, $opts);
}

/**
 * The problems in a document, in source order: markup that was read some other
 * way than it looks (`"warning"`) or could not be read as written (`"error"`).
 * An empty list means the document is clean.
 * @param src {string} the rST source
 * @return {list of Diagnostic} the problems found
 */
export func check(src as string) as list of Diagnostic {
    return run($src, defaultOptions()).diags;
}

/**
 * Render reStructuredText to HTML. Safe by default: everything is escaped
 * (raw HTML passes only with `opts.allowRawHtml`) and link targets go through
 * `doctree`'s URL filter.
 * @param src {string} the rST source
 * @param opts? {Options} the parse and render options; left out, the defaults
 * @return {string} the rendered HTML
 * @throws {Error} kind `"rst"` on the first problem when `opts.strict` is set
 */
export func toHtml(src as string, opts? as Options) as string {
    def html as doctree.HtmlOptions;
    $html.allowRawHtml = $opts.allowRawHtml;
    return doctree.renderHtml(parse($src, $opts), $html);
}

/**
 * Render reStructuredText to well-formed XHTML (void elements self-close).
 * @param src {string} the rST source
 * @return {string} the rendered XHTML
 */
export func toXhtml(src as string) as string {
    return doctree.render("xhtml", parse($src));
}

/**
 * The link a `:pep:` or `:rfc:` role makes of its content, for another markup
 * reader that offers the same roles (MyST's `{pep}` / `{rfc}`). A PEP number is
 * 0 to 9999; an RFC number is 1 to 99999 and may carry a section
 * (`2822#section-3`, kept as the URL's fragment).
 * @param role {string} `pep` or `rfc` (also `pep-reference` / `rfc-reference`, any case)
 * @param content {string} the role's content, as written
 * @return {doctree.Node} a `link` node: text `PEP 8` / `RFC 2822`
 * @throws {Error} kind "rst" for another role or an invalid number; the message is the
 *   diagnostic `check` reports for it
 */
export func roleLink(role as string, content as string) as doctree.Node {
    def kind as string init "";
    match (strings.lower($role)) {
        when "pep", "pep-reference" { $kind = "PEP"; }
        when "rfc", "rfc-reference" { $kind = "RFC"; }
        else { rstFail("roleLink takes the pep or rfc role, not \"" + $role + "\"."); }
    }
    def problem as string init numberedProblem($kind, $content);
    if ($problem != "") {
        rstFail($problem);
    }
    return numberedTarget($kind, $content);
}

/**
 * Render reStructuredText to styled terminal text.
 * @param src {string} the rST source
 * @return {string} the rendered text, with ANSI styling
 */
export func toAnsi(src as string) as string {
    return doctree.render("ansi", parse($src));
}

/**
 * The document title: the text of the promoted title heading, or "" when the
 * document has none.
 * @param doc {doctree.Node} a document from `parse`
 * @return {string} the title text
 */
export func title(doc as doctree.Node) as string {
    for (def c in $doc.children) {
        if ($c.kind == "heading" and firstClass($c) == "title") {
            return doctree.text($c);
        }
    }
    return "";
}

/**
 * The bibliographic fields of a document (the field list at its top, such as
 * `:Author:` or `:Version:`), keyed by lowercased field name, each value the
 * field's flattened text. Empty when the document has no docinfo.
 * @param doc {doctree.Node} a document from `parse`
 * @return {map of string to string} field name to text
 */
export func docinfo(doc as doctree.Node) as map of string to string {
    def out as map of string to string init {};
    for (def c in $doc.children) {
        if ($c.kind == "definition_list" and maps.has($c.attrs, "class") and
            $c.attrs["class"] == "docinfo") {
            def k as int init 0;
            while ($k + 1 < len($c.children)) {
                def name as string init strings.lower(strings.trim(doctree.text($c.children[$k])));
                $out[$name] = strings.trim(doctree.text($c.children[$k + 1]));
                $k = $k + 2;
            }
        }
    }
    return $out;
}

# docMeta is a parsed document's metadata (`Node.meta`): its promoted title
# and subtitle, and its docinfo fields. `Author` gives one author and
# `Authors` several (a list, or text split at `;`, else at `,`), `Date` the
# date, `Keywords` the keywords (split the same way); any other field goes
# into `extra` under its lowercased name, as `docinfo` keys it.
func docMeta(doc as doctree.Node) as doctree.Meta {
    def m as doctree.Meta;
    $m.title = title($doc);
    for (def c in $doc.children) {
        if ($c.kind == "paragraph" and firstClass($c) == "subtitle") {
            $m.subtitle = doctree.text($c);
        }
        if ($c.kind != "definition_list" or not maps.has($c.attrs, "class") or
            $c.attrs["class"] != "docinfo") {
            continue;
        }
        def k as int init 0;
        while ($k + 1 < len($c.children)) {
            def name as string init strings.lower(strings.trim(doctree.text($c.children[$k])));
            def value as string init strings.trim(doctree.text($c.children[$k + 1]));
            match ($name) {
                when "author" { $m.authors[] = $value; }
                when "authors" {
                    for (def a in nameList($c.children[$k + 1])) {
                        $m.authors[] = $a;
                    }
                }
                when "date" { $m.date = $value; }
                when "keywords" { $m.keywords = nameList($c.children[$k + 1]); }
                else { $m.extra[$name] = $value; }
            }
            $k = $k + 2;
        }
    }
    return $m;
}

# nameList reads a docinfo field body holding several names: one per item of
# a list, else its text split at `;` (or `,` when it has none), trimmed, empty
# ones dropped.
func nameList(body as doctree.Node) as list of string {
    def parts as list of string init [];
    def lst as doctree.Node init doctree.get($body, "list");
    if ($lst.kind == "list") {
        for (def item in $lst.children) {
            $parts[] = doctree.text($item);
        }
    } else {
        def text as string init doctree.text($body);
        def sep as string init ",";
        if (strings.contains($text, ";")) {
            $sep = ";";
        }
        $parts = strings.split($text, $sep);
    }
    def out as list of string init [];
    for (def p in $parts) {
        def t as string init strings.trim($p);
        if ($t != "") {
            $out[] = $t;
        }
    }
    return $out;
}

# --- writing a tree as reStructuredText (M31.5) -------------------------

include "./doc_write_shared.inc.j";
include "./rst_write.inc.j";

# rwKc is what the writer expresses of one kind.
func rwKc(fields as list of string, attrs as list of string) as doctree.KindCaps {
    return doctree.KindCaps{
        fields: $fields,
        attrs: $attrs,
        attrPattern: "",
        inner: [],
        unwrapped: false
    };
}

# rwPlainKc is rwKc for inline markup, which holds plain text only.
func rwPlainKc(fields as list of string) as doctree.KindCaps {
    def kcs as doctree.KindCaps init rwKc($fields, []);
    $kcs.inner = ["text"];
    return $kcs;
}

# rwLinkKc is a link's entry: text, or one image (whose link it is).
func rwLinkKc() as doctree.KindCaps {
    def kcs as doctree.KindCaps init rwPlainKc(["url"]);
    $kcs.inner = ["text", "image"];
    return $kcs;
}

/**
 * What `write` expresses: the blocks and inline markup `parse` reads. A
 * document's metadata is written through the title, subtitle and docinfo
 * field list the tree holds (`parse` derives it from them); a heading writes
 * its `id` and `title` class as `parse` gives them, a code block its
 * language (or the `literal-block` class of a `::` block), a list its
 * `start` and `enumtype`, a table its `headerRows`, the directives their
 * classes, a contents list its title and `depth` (`.. contents::`), an
 * option list its options (code spans of class `option`). A block's `id` is
 * written as a target before it and its other classes as `.. class::`. A table
 * with a title is a `.. list-table::`, a span of class `target` an inline
 * target, a contents list of class `contents local` without a title is made
 * again, and a footnote has a number or a symbol. Inline markup holds plain
 * text only: markup in it is written as its text. A link holds text, or alone
 * in its paragraph or figure an image (`:target:`). There is
 * no strikethrough, highlight, underline, line break, raw inline HTML,
 * cross-reference, page break, task item, cell span or alignment, link title
 * or language, and no `number` (`doctree.number`) on a heading, figure or
 * table.
 */
export def const WRITE_CAPS as doctree.Caps init doctree.Caps{
    name: "rst",
    extensions: "",
    kinds: {
        "document": rwKc(
            [
                "meta/title",
                "meta/subtitle",
                "meta/authors",
                "meta/date",
                "meta/keywords",
                "meta/extra"
            ],
            []),
        "heading": rwKc(["level"], ["id", "class"]),
        "paragraph": rwKc([], ["class", "id"]),
        "code": rwKc(["text", "lang"], ["class", "info", "id"]),
        "list": rwKc(["ordered"], ["start", "enumtype", "class", "id"]),
        "item": rwKc([], []),
        "definition_list": rwKc([], ["class", "id"]),
        "def_term": rwKc([], []),
        "def_desc": rwKc([], []),
        "table": rwKc(["title"], ["headerRows", "class", "id"]),
        "row": rwKc([], []),
        "cell": rwKc([], []),
        "quote": rwKc([], ["class", "id"]),
        "admonition": rwKc(["lang", "title"], ["class", "id"]),
        "thematic_break": rwKc([], []),
        "html_block": rwKc(["text"], ["class", "id"]),
        "line_block": rwKc([], ["class", "id"]),
        "line": rwKc([], []),
        "footnote": rwKc([], ["label", "id", "backref", "class"]),
        "citation": rwKc([], ["label", "id", "class"]),
        "figure": rwKc([], ["class", "width", "id"]),
        "caption": rwKc([], []),
        "legend": rwKc([], []),
        "topic": rwKc(["title"], ["class", "id"]),
        "rubric": rwKc([], ["class", "id"]),
        "container": rwKc([], ["class", "id"]),
        "math": rwKc(["text"], ["class", "id"]),
        "toc": rwKc(["title"], ["depth"]),
        "text": rwKc(["text"], []),
        "codespan": rwKc(["text"], ["class"]),
        "strong": rwPlainKc([]),
        "emphasis": rwPlainKc([]),
        "subscript": rwPlainKc([]),
        "superscript": rwPlainKc([]),
        "link": rwLinkKc(),
        "image": rwKc(["text", "url"], ["width", "height", "class"]),
        "footnote_ref": rwKc(["text", "url"], ["id"]),
        "citation_ref": rwKc(["text", "url"], []),
        "span": rwKc([], ["class", "id"]),
        "cite": rwPlainKc([]),
        "abbr": rwPlainKc(["title"]),
        "math_inline": rwKc(["text"], [])
    }
};

/**
 * Options for `write`. `WriteOptions{}` is the default.
 * @field width {int} the line width paragraphs are wrapped to, at the spaces
 *   of their text (0, the default: one line per paragraph)
 * @field bullet {string} an unordered list's bullet: "-" (the default),
 *   "*" or "+"
 * @field headingChars {string} the adornment of each section level, the
 *   title's first: seven different punctuation characters (default
 *   `=-~^"'+`); a document with a subtitle uses the second for it
 *   and the rest from level 2 on
 * @field onLoss {string} "refuse" (the default): what reST cannot express
 *   is a `"doctree"` error naming the node; "drop": it is left out
 * @field extension {func(doctree.Node) as string} writes an extension node
 *   (see `doctree.extensionName`), which is otherwise a loss: a block's reST
 *   text or an inline's, used as it is. Output holding one is not read back
 */
export def struct WriteOptions {
    width as int,
    bullet as string init "-",
    headingChars as string init RW_CHARS,
    onLoss as string init "refuse",
    extension as func(doctree.Node) as string
};

# rwHasExtension reports whether an extension node sits in the tree.
func rwHasExtension(n as doctree.Node) as bool {
    if (doctree.extensionName($n) != "") {
        return true;
    }
    for (def c in $n.children) {
        if (rwHasExtension($c)) {
            return true;
        }
    }
    return false;
}

func rwCheckOptions(o as WriteOptions) {
    if ($o.width < 0) {
        rstWriteFail("width must not be negative, got {$o.width}");
    }
    if (not lists.contains(["-", "*", "+"], $o.bullet)) {
        rstWriteFail("bullet must be -, * or +, got \"" + $o.bullet + "\"");
    }
    def cs as list of string init strings.chars($o.headingChars);
    if (len($cs) != 7 or len(lists.unique($cs)) != 7) {
        rstWriteFail("headingChars must be seven different characters, got \"" + $o.headingChars +
            "\"");
    }
    for (def c in $cs) {
        if (not strings.contains(ADORNMENT, $c)) {
            rstWriteFail("headingChars must be punctuation, got \"" + $c + "\"");
        }
    }
}

func rstWriteFail(msg as string) {
    throw Error{kind: "doctree", message: "rst.write: " + $msg};
}

/**
 * Write a document tree (or a single block) as reStructuredText that `parse`
 * reads back as the same tree. What reST cannot express (`WRITE_CAPS`, and
 * shapes the table cannot say: section titles stand at the top level, ...) is
 * refused, or left out with `onLoss`
 * "drop". Either way the output is read back before it is returned and must
 * hold the tree, less what "drop" left out; what the reader adds of its own
 * (a section's `id`, the title class and metadata of a lone title, a table's
 * `headerRows`, a footnote's ids) is allowed (`doctree.difference`), and a
 * lone paragraph in an item, a definition or a cell is its text. "drop" keeps
 * text where it can: a line break is a space, a footnote label reST has no
 * form for the next free number. The trees `parse` builds
 * from the M32.11 fuzz write back as themselves; a tree reST cannot write is
 * refused, never written wrong.
 * @param tree {doctree.Node} the document (or block) to write
 * @param opts? {WriteOptions} the options (`WriteOptions{}` when left out)
 * @return {string} the reST, ending in a newline (empty for an empty
 *   document)
 * @throws {Error} kind "doctree": a bad option; under "refuse", a loss or a
 *   construct reST cannot write, naming its JSON Pointer in the tree's normal
 *   form; under either, output that reads back differently
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * def o as rst.WriteOptions;
 * io.printf("%s", rst.write(markdown.parse("Some *text*.\n"), $o));
 * # Some *text*.
 */
export func write(tree as doctree.Node, opts? as WriteOptions) as string {
    rwCheckOptions($opts);
    def caps as doctree.Caps init WRITE_CAPS;
    if ($opts.extension != null) {
        $caps.extensions = "whole";
    }
    def drop as bool init $opts.onLoss == "drop";
    if ($drop) {
        # A line break leaves a space (rwEased), so words do not run together.
        $caps.kinds["line_break"] = rwKc([], []);
    }
    def t as doctree.Node init doctree.fitTo($tree, $caps, $opts.onLoss, "rst.write");
    if ($drop) {
        $t = rwEased($t);
    } elseif ($opts.extension == null or not rwHasExtension($t)) {
        rwCheckNotes($t);
    }
    def retries as int init 0;
    while (true) {
        def lost as channel of RwLoss init channel.make(WD_LOSS_BATCH);
        def found as list of RwLoss init [];
        def out as string init "";
        try {
            $out = rwWriteFitted($t, $opts, $lost);
        } catch (e) {
            if ($e.kind != RW_LOSS) {
                throw $e;
            }
            $found[] = $e;
        }
        while (channel.size($lost) > 0) {
            $found[] = channel.recv($lost);
        }
        def next as WdDropped;
        if (len($found) > 0) {
            $next = rwDropAll($t, $found);
        } else {
            def d as string init rwDiffers($t, $out, $opts);
            if ($d == "") {
                return $out;
            }
            $retries = $retries + 1;
            if (not $drop or $retries > WD_RETRIES) {
                rstWriteFail($d + ": does not read back as written (onLoss \"" + $opts.onLoss +
                    "\")");
            }
            $t = rwShaped($t);
            $next = wdDropDifference($t, wdOwn($t, $d));
            if (not $next.empty and $next.tree == $t) {
                rstWriteFail($d + ": does not read back as written: nothing to leave out");
            }
            $next.tree = rwEased($next.tree);
        }
        if ($next.empty) {
            return "";
        }
        $t = $next.tree;
    }
    return "";
}

# rwCheckNotes refuses footnotes labelled otherwise than reST can.
func rwCheckNotes(t as doctree.Node) {
    if ($t.kind != "document" or not wdHasNotes($t)) {
        return null;
    }
    def d as string init doctree.difference(
        wdUnlinked($t),
        doctree.normalize(wdUnlinked(rwNotes($t))));
    if ($d != "") {
        rstWriteFail($d + ": a footnote has a number of its own or the symbol of its turn, " +
            "and a reference names a note (onLoss \"refuse\")");
    }
}

# rwDiffers is where the output reads back differently from the tree, or from
# the tree in the reader's shape ("" for nowhere). Output of a hook is not read
# back.
func rwDiffers(t as doctree.Node, out as string, opts as WriteOptions) as string {
    if ($opts.extension != null and rwHasExtension($t)) {
        return "";
    }
    def back as doctree.Node init parse($out);
    if (wdDiffers($t, $back) == "") {
        return "";
    }
    return wdDiffers(rwShaped($t), $back);
}

# rwWriteFitted writes a fitted tree. Under "drop" what cannot be written goes
# into `lost`; the output then is not the tree, and `write` takes the losses out
# of the tree and writes again.
func rwWriteFitted(t as doctree.Node, opts as WriteOptions, lost as channel of RwLoss) as string {
    def ctx as RwCtx;
    $ctx.refuse = $opts.onLoss != "drop";
    $ctx.lost = $lost;
    $ctx.where = "rst.write";
    $ctx.width = $opts.width;
    $ctx.bullet = $opts.bullet;
    $ctx.chars = $opts.headingChars;
    $ctx.hook = $opts.extension;
    def out as string init "";
    if ($t.kind == "document") {
        def kids as list of doctree.Node init $t.children;
        $ctx.subtitle = len($kids) > 1 and $kids[0].kind == "heading" and
            $kids[1].kind == "paragraph" and firstClass($kids[1]) == "subtitle";
        rwHeadings($kids, $ctx);
        rwMeta($t, $ctx);
        $out = rwBlocks($kids, $ctx, "/root", $opts.width, true);
    } else {
        if ($t.kind == "heading" and $t.level != 1) {
            rwLoseLevel($ctx, "/root/level", "rst reads the first section title as level 1", 1);
        }
        $out = rwBlocks([$t], $ctx, "", $opts.width, true);
    }
    if ($out == "") {
        return "";
    }
    return $out + "\n";
}

# firstClass is the first of a node's classes, or "": `title` and `subtitle`
# are what the reader gives the promoted ones, before any of their own.
func firstClass(n as doctree.Node) as string {
    return strings.split(attrOf($n, "class"), " ")[0];
}

# attrOf is a node's attribute `name`, or "".
func attrOf(n as doctree.Node, name as string) as string {
    if (maps.has($n.attrs, $name)) {
        return $n.attrs[$name];
    }
    return "";
}
