# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.25.0
#
# rst_tables.inc.j - grid tables and simple tables for the rst module. Included
# (textual splice) into rst.j; it declares no `use` of its own and relies on the
# includer's imports and helpers. Private to the rst module.
#
# Both kinds become a doctree `table` of `row`s of `cell`s. A cell holds blocks
# (it is parsed like any other body), unwrapped to its inline children when it
# is a single paragraph. A spanning cell carries `colspan` / `rowspan` attrs and
# the table its header row count in `headerRows`. A table that cannot be read is
# kept as a literal block of its source, with an error diagnostic.

# A grid table's top border, and the `+===+` line that ends its header rows.
def const GRID_TOP_RE as string init '^\+(?:-+\+)+$';
def const GRID_BORDER_RE as string init '^\+(?:[-=]+\+)+$';
def const GRID_HEAD_SEP_RE as string init '^\+(?:=+\+)+$';
# A simple table's border: two or more runs of `=` (one run is a section
# adornment). Interior borders may have fewer runs; a `-` line under a row
# marks that row's column spans.
def const SIMPLE_TOP_RE as string init '^=+(?: +=+)+$';
def const SIMPLE_BORDER_RE as string init '^=+(?: +=+)*$';
def const SIMPLE_SPAN_RE as string init '^-+(?: +-+)*$';
# Tables bigger than this many cells are refused (kind "limit"), so a hostile
# document cannot make the cell scan run without bound; so is a simple table
# whose text lines times its columns come to more than MAX_TABLE_LINES, as each
# cell is cut out of every line of its row.
def const MAX_TABLE_CELLS as int init 20000;
def const MAX_TABLE_LINES as int init 1000000;

# One grid-table cell: the corners of its box, in table coordinates.
def struct GridCell {
    top as int,
    left as int,
    bottom as int,
    right as int
};

# The bottom-right corner scanCell found for a top-left one, or ok false.
def struct CellScan {
    ok as bool,
    bottom as int,
    right as int
};

# A column of a simple table: where it starts and (exclusive) ends.
def struct Span {
    start as int,
    stop as int
};

# A simple-table row while it is read: its text lines, the source index of its
# first line, and the column groups its cells cover (from a `-` span line, or
# one column each).
def struct SimpleRow {
    lines as list of string,
    first as int,
    groups as list of Span
};

# tableFallback keeps a table that could not be read as a literal block of its
# source, after an error diagnostic, so no content disappears.
func tableFallback(lines as list of string, i as int, next as int, base as int, msg as string) {
    def code as doctree.Node init mk("code");
    $code.text = strings.join($lines[$i..$next], "\n");
    $code.attrs = {"class": "literal-block"};
    return Step{nodes: [diagNode("error", $base + $i, $msg), $code], next: $next};
}

# cellNode parses a cell's text lines (already cut out of the table) as body
# blocks: dedented by their common indent, blank lines around them dropped.
# The lines start on source line `line` at source column `col` (0-based; -1
# when the text has no source column, as a CSV cell's).
func cellNode(text as list of string, line as int, col as int, nest as Nest) {
    def minInd as int init -1;
    def first as int init -1;
    def last as int init -1;
    for (def k in 0..len($text)) {
        if (len($text[$k]) == 0) {
            continue;
        }
        if ($first < 0) {
            $first = $k;
        }
        $last = $k;
        def ind as int init indentOf($text[$k]);
        if ($minInd < 0 or $ind < $minInd) {
            $minInd = $ind;
        }
    }
    def cell as doctree.Node init mk("cell");
    $cell.line = $line;
    $cell.col = $col + 1;
    if ($first < 0) {
        return $cell;
    }
    def body as list of string init [];
    for (def k in $first..$last + 1) {
        if (len($text[$k]) == 0) {
            $body[] = "";
        } else {
            $body[] = $text[$k][$minInd..];
        }
    }
    # Unknown stays unknown: a block in the cell then has column 0.
    def bodyCol as int init -1;
    if ($col >= 0) {
        $bodyCol = $col + $minInd;
    }
    $cell.children = compactCell(parseBlocks(
        $body,
        $line + $first,
        $bodyCol,
        deeper($nest, $nest.nodes),
        false));
    return $cell;
}

# compactCell unwraps a cell that is one paragraph to its inline children (the
# way docutils' HTML writer prints a simple cell); anything else stays blocks.
func compactCell(kids as list of doctree.Node) {
    def real as int init 0;
    def para as int init -1;
    for (def k in 0..len($kids)) {
        if ($kids[$k].kind == "rst_diag") {
            continue;
        }
        $real = $real + 1;
        if ($kids[$k].kind == "paragraph" and len($kids[$k].attrs) == 0) {
            $para = $k;
        }
    }
    if ($real != 1 or $para < 0) {
        return $kids;
    }
    def out as list of doctree.Node init [];
    for (def k in 0..len($kids)) {
        if ($k == $para) {
            for (def c in $kids[$k].children) {
                $out[] = $c;
            }
        } else {
            $out[] = $kids[$k];
        }
    }
    return $out;
}

# spanCell sets a cell's colspan / rowspan attrs when they are above 1.
func spanCell(cell as doctree.Node, cols as int, rows as int) {
    def c as doctree.Node init $cell;
    if ($cols > 1) {
        $c.attrs["colspan"] = "{$cols}";
    }
    if ($rows > 1) {
        $c.attrs["rowspan"] = "{$rows}";
    }
    return $c;
}

func tableOf(rows as list of doctree.Node, headerRows as int) {
    def t as doctree.Node init withChildren("table", $rows);
    $t.attrs = {"headerRows": "{$headerRows}"};
    return $t;
}

# --- grid tables -------------------------------------------------------

# gridTable reads the grid table starting at the `+---+` line i: the lines up to
# the first blank one, which must form a rectangle closed by a border line.
# Cells are found the way docutils finds them - from each top-left corner, scan
# right along the top edge to a `+` from which an edge runs down, then left
# along the bottom and back up - so a cell may span rows and columns.
func gridTable(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def n as int init len($lines);
    def j as int init $i;
    while ($j < $n and len($lines[$j]) > 0 and
        (strings.startsWith($lines[$j], "+") or strings.startsWith($lines[$j], "|"))) {
        $j = $j + 1;
    }
    def width as int init len($lines[$i]);
    for (def k in $i..$j) {
        def l as string init $lines[$k];
        def end as string init $l[len($l) - 1..];
        if (len($l) != $width or ($end != "+" and $end != "|")) {
            return tableFallback(
                $lines,
                $i,
                $j,
                $base,
                "Malformed table: the lines are not all the same width.");
        }
    }
    if ($j - $i < 3 or not regex.matches(GRID_BORDER_RE, $lines[$j - 1])) {
        return tableFallback(
            $lines,
            $i,
            $j,
            $base,
            "Malformed table: no bottom table border found.");
    }
    def rows as list of list of string init [];
    def headSep as int init -1;
    for (def k in $i..$j) {
        def l as string init $lines[$k];
        if ($k > $i and $k < $j - 1 and regex.matches(GRID_HEAD_SEP_RE, $l)) {
            if ($headSep >= 0) {
                return tableFallback(
                    $lines,
                    $i,
                    $j,
                    $base,
                    "Malformed table: multiple head/body row separators.");
            }
            $headSep = $k - $i;
            $l = strings.replace($l, "=", "-");
        }
        $rows[] = strings.chars($l);
    }
    # The rows travel in a struct: a struct parameter is borrowed, a bare
    # `list of list` would be copied by every scan helper call.
    def g as Grid init Grid{rows: $rows};
    def cells as list of GridCell init scanGrid($g);
    if (len($cells) == 0) {
        return tableFallback(
            $lines,
            $i,
            $j,
            $base,
            "Malformed table: the cells do not fit together.");
    }
    return oneStep(gridStructure($g, $cells, $headSep, $base + $i, $col, $nest), $j);
}

# Grid holds a grid table's characters, one row per source line.
def struct Grid {
    rows as list of list of string
};

# The `+` signs of a grid and how its lines join them. A `+` is named by
# row * width + column. `right` and `down` are the next `+` on the same run of
# border characters, `reach` the column its run to the right ends at (its last
# `+`), `bottom` the row its run down ends at.
def struct GridLines {
    right as map of int to int,
    down as map of int to int,
    reach as map of int to int,
    bottom as map of int to int
};

# gridLines reads the lines of a grid, from the bottom right corner to the top
# left one.
func gridLines(g as Grid) as GridLines {
    def out as GridLines;
    def width as int init len($g.rows[0]);
    # Per column: the row last seen on a run down, that run's end and its
    # topmost `+` so far (-1 for none).
    def seen as list of int init lists.replicate([-1], $width);
    def ends as list of int init lists.replicate([-1], $width);
    def plus as list of int init lists.replicate([-1], $width);
    def r as int init len($g.rows) - 1;
    while ($r >= 0) {
        def line as string init strings.join($g.rows[$r], "");
        def ms as list of regex.Match init regex.findAll('[+|]', $line);
        # The `+` right of the current one (-1 for none).
        def after as int init -1;
        def k as int init len($ms) - 1;
        while ($k >= 0) {
            def c as int init $ms[$k].start;
            if ($seen[$c] != $r + 1) {
                $ends[$c] = $r;
                $plus[$c] = -1;
            }
            $seen[$c] = $r;
            if ($ms[$k].text == "+") {
                def key as int init $r * $width + $c;
                $out.reach[$key] = $c;
                if ($after >= 0 and
                    $line[$c + 1..$after] == strings.replicate("-", $after - $c - 1)) {
                    $out.right[$key] = $after;
                    $out.reach[$key] = $out.reach[$r * $width + $after];
                }
                $after = $c;
                $out.bottom[$key] = $ends[$c];
                if ($plus[$c] >= 0) {
                    $out.down[$key] = $plus[$c];
                }
                $plus[$c] = $r;
            }
            $k = $k - 1;
        }
        $r = $r - 1;
    }
    return $out;
}

# scanGrid finds every cell of a grid, as docutils' GridTableParser does:
# corners are taken in (top, left) order, `done[c]` is the last grid row column
# c is filled to. An empty result means the grid is malformed.
func scanGrid(g as Grid) {
    def bottom as int init len($g.rows) - 1;
    def right as int init len($g.rows[0]) - 1;
    def done as list of int init lists.replicate([-1], $right + 1);
    def gl as GridLines init gridLines($g);
    # Pending corners, smallest (top, left) first, in a binary min-heap of
    # top * stride + left. A corner on the bottom border or the right edge
    # starts no cell and is never queued, so a wide one-row table keeps one
    # pending corner, not one per column.
    def stride as int init $right + 1;
    def pq as CornerHeap init CornerHeap{keys: [0], size: 1};
    def cells as list of GridCell init [];
    while ($pq.size > 0) {
        def key as int init $pq.keys[0];
        $pq = popCorner($pq);
        def top as int init $key // $stride;
        def left as int init $key % $stride;
        if ($top <= $done[$left]) {
            continue;
        }
        def cs as CellScan init scanCell($gl, $top, $left, $stride);
        if (not $cs.ok) {
            # Corners come in order, so no later cell can fill this place.
            return [];
        }
        for (def c in $left..$cs.right) {
            if ($done[$c] != $top - 1) {
                return [];
            }
            $done[$c] = $cs.bottom - 1;
        }
        $cells[] = GridCell{top: $top, left: $left, bottom: $cs.bottom, right: $cs.right};
        if (len($cells) > MAX_TABLE_CELLS) {
            rstLimit("table too large (over {MAX_TABLE_CELLS} cells)");
        }
        if ($cs.right < $right) {
            $pq = pushCorner($pq, $top * $stride + $cs.right);
        }
        if ($cs.bottom < $bottom) {
            $pq = pushCorner($pq, $cs.bottom * $stride + $left);
        }
    }
    for (def c in 0..$right) {
        if ($done[$c] != $bottom - 1) {
            return [];
        }
    }
    return $cells;
}

# CornerHeap is a binary min-heap of corner keys; `keys` past `size` are spare.
def struct CornerHeap {
    keys as list of int,
    size as int
};

# pushCorner adds a key; call it as `$h = pushCorner($h, key);`.
func pushCorner(h as CornerHeap, key as int) { # lint-disable: L205
    if ($h.size < len($h.keys)) {
        $h.keys[$h.size] = $key;
    } else {
        $h.keys[] = $key;
    }
    def k as int init $h.size;
    $h.size = $h.size + 1;
    while ($k > 0) {
        def up as int init ($k - 1) // 2;
        if ($h.keys[$up] <= $h.keys[$k]) {
            break;
        }
        def t as int init $h.keys[$up];
        $h.keys[$up] = $h.keys[$k];
        $h.keys[$k] = $t;
        $k = $up;
    }
    return $h;
}

# popCorner drops the smallest key (read it from keys[0] first); call it as
# `$h = popCorner($h);`.
func popCorner(h as CornerHeap) { # lint-disable: L205
    $h.size = $h.size - 1;
    $h.keys[0] = $h.keys[$h.size];
    def k as int init 0;
    def sinking as bool init true;
    while ($sinking) {
        def small as int init $k;
        def a as int init 2 * $k + 1;
        if ($a < $h.size and $h.keys[$a] < $h.keys[$small]) {
            $small = $a;
        }
        if ($a + 1 < $h.size and $h.keys[$a + 1] < $h.keys[$small]) {
            $small = $a + 1;
        }
        if ($small == $k) {
            $sinking = false;
        } else {
            def t as int init $h.keys[$small];
            $h.keys[$small] = $h.keys[$k];
            $h.keys[$k] = $t;
            $k = $small;
        }
    }
    return $h;
}

# scanCell finds the cell whose top-left corner is at (top, left): the leftmost
# `+` on the edge to the right from which an edge runs down to a row whose
# edge runs back to the left one, and the first such row. A row that ends left
# of one `+` ends left of the later ones too, so each is looked at once.
func scanCell(gl as GridLines, top as int, left as int, width as int) as CellScan {
    def none as CellScan init CellScan{ok: false, bottom: 0, right: 0};
    def c as int init maps.get($gl.right, $top * $width + $left, -1);
    def r as int init maps.get($gl.down, $top * $width + $left, -1);
    while ($c >= 0 and $r >= 0) {
        if ($gl.reach[$r * $width + $left] < $c) {
            $r = maps.get($gl.down, $r * $width + $left, -1);
        } elseif ($r <= $gl.bottom[$top * $width + $c]) {
            return CellScan{ok: true, bottom: $r, right: $c};
        } else {
            $c = maps.get($gl.right, $top * $width + $c, -1);
        }
    }
    return $none;
}

# gridStructure turns the found cells into rows: the distinct top / bottom rows
# and left / right columns of all the cells are the table's row and column
# boundaries, and a cell spans the boundaries between its edges.
func gridStructure(
    g as Grid,
    cells as list of GridCell,
    headSep as int,
    line as int,
    col as int,
    nest as Nest) {
    def rowB as list of bool init [];
    for (def r in 0..len($g.rows)) {
        $rowB[] = false;
    }
    def colB as list of bool init [];
    for (def c in 0..len($g.rows[0])) {
        $colB[] = false;
    }
    for (def cell in $cells) {
        $rowB[$cell.top] = true;
        $rowB[$cell.bottom] = true;
        $colB[$cell.left] = true;
        $colB[$cell.right] = true;
    }
    def rowIdx as list of int init boundaryIndex($rowB);
    def colIdx as list of int init boundaryIndex($colB);
    def rows as list of doctree.Node init [];
    def cur as int init -1;
    def row as doctree.Node init mk("row");
    for (def cell in $cells) {
        if ($rowIdx[$cell.top] != $cur) {
            if ($cur >= 0) {
                $rows[] = $row;
            }
            $row = mk("row");
            # A row starts at its first cell's text.
            $row.line = $line + $cell.top + 1;
            $row.col = $col + $cell.left + 2;
            $cur = $rowIdx[$cell.top];
        }
        def text as list of string init [];
        for (def r in $cell.top + 1..$cell.bottom) {
            $text[] = strings.trimRight(strings.join($g.rows[$r][$cell.left + 1..$cell.right], ""));
        }
        def node as doctree.Node init cellNode(
            $text,
            $line + $cell.top + 1,
            $col + $cell.left + 1,
            $nest);
        $nest.nodes = addCount($nest.nodes, $node);
        $row.children[] = spanCell(
            $node,
            $colIdx[$cell.right] - $colIdx[$cell.left],
            $rowIdx[$cell.bottom] - $rowIdx[$cell.top]);
    }
    $rows[] = $row;
    def headerRows as int init 0;
    if ($headSep >= 0) {
        $headerRows = $rowIdx[$headSep];
    }
    return tableOf($rows, $headerRows);
}

# boundaryIndex numbers the boundary positions in a flag list: entry k is how
# many boundaries come before position k (so a boundary's own index).
func boundaryIndex(flags as list of bool) {
    def out as list of int init [];
    def count as int init 0;
    for (def f in $flags) {
        $out[] = $count;
        if ($f) {
            $count = $count + 1;
        }
    }
    return $out;
}

# --- simple tables -----------------------------------------------------

# Where a simple table ends: `end` its last border (-1 for none), `head` the
# border under its header rows (-1 for none); without an end, `problem` and the
# line `stop` after what is kept as a literal block.
def struct SimpleEnd {
    end as int,
    head as int,
    problem as string,
    stop as int
};

# simpleEnd finds the end of the simple table whose top border is line i: its
# second border below the top, or a border followed by a blank line (or the
# end); a border before that ends the header rows. Every border is as long as
# the top one.
func simpleEnd(lines as list of string, i as int) {
    def n as int init len($lines);
    def out as SimpleEnd init SimpleEnd{
        end: -1,
        head: -1,
        problem: "no bottom table border found.",
        stop: $i + 1
    };
    for (def j in $i + 1..$n) {
        if (len($lines[$j]) == 0 or not regex.matches(SIMPLE_BORDER_RE, $lines[$j])) {
            continue;
        }
        if (len($lines[$j]) != len($lines[$i])) {
            $out.problem = "a border does not match the top border.";
            break;
        }
        if ($out.head >= 0 or $j + 1 == $n or len($lines[$j + 1]) == 0) {
            $out.end = $j;
            return $out;
        }
        $out.head = $j;
    }
    # What is kept ends at the border found, or at the first blank line.
    if ($out.head >= 0) {
        $out.stop = $out.head + 1;
        $out.problem = "no bottom table border found or no blank line after it.";
        return $out;
    }
    while ($out.stop < $n and len($lines[$out.stop]) > 0) {
        $out.stop = $out.stop + 1;
    }
    return $out;
}

# simpleTable reads the simple table whose top border is line i (simpleEnd).
# Columns come from the top border's runs of `=`; text in the last column may
# run past its border. A line whose first column is blank continues the row
# above, and a `-` line under a row groups its columns into spanning cells.
func simpleTable(lines as list of string, i as int, base as int, col as int, nest as Nest) {
    def n as int init len($lines);
    def found as SimpleEnd init simpleEnd($lines, $i);
    def end as int init $found.end;
    if ($end < 0) {
        return tableFallback($lines, $i, $found.stop, $base, "Malformed table: " + $found.problem);
    }
    def headSep as int init $found.head;
    def cols as list of Span init columnsOf($lines[$i]);
    def single as list of Span init oneColumnEach($cols);
    def rows as list of SimpleRow init [];
    def work as int init 0;
    def pendingBlank as bool init false;
    for (def k in $i + 1..$end) {
        def l as string init $lines[$k];
        if ($k == $headSep) {
            $pendingBlank = false;
            continue;
        }
        if (len($l) == 0) {
            $pendingBlank = true;
            continue;
        }
        def nr as int init len($rows);
        $work = $work + len($cols);
        if ($work > MAX_TABLE_LINES) {
            rstLimit("table too large (over {MAX_TABLE_LINES} lines times columns)");
        }
        if (regex.matches(SIMPLE_SPAN_RE, $l) and $nr > 0) {
            def groups as list of Span init spanGroups($l, $cols);
            if (len($groups) == 0) {
                return tableFallback(
                    $lines,
                    $i,
                    $end + 1,
                    $base,
                    "Malformed table: a column span underline does not match the columns.");
            }
            $rows[$nr - 1].groups = $groups;
            $pendingBlank = false;
            continue;
        }
        def lead as string init "";
        if (len($l) > $cols[0].start) {
            $lead = strings.trim($l[$cols[0].start..minInt(len($l), $cols[0].stop)]);
        }
        if ($nr > 0 and $lead == "" and
            ($k < $headSep or $headSep < 0 or $rows[$nr - 1].first > $headSep)) {
            if ($pendingBlank) {
                $rows[$nr - 1].lines[] = "";
            }
            $rows[$nr - 1].lines[] = $l;
        } else {
            if (($nr + 1) * len($cols) > MAX_TABLE_CELLS) {
                rstLimit("table too large (over {MAX_TABLE_CELLS} cells)");
            }
            $rows[] = SimpleRow{lines: [$l], first: $k, groups: $single};
        }
        $pendingBlank = false;
    }
    def out as list of doctree.Node init [];
    def headerRows as int init 0;
    for (def r in $rows) {
        if (marginText($r, $cols)) {
            return tableFallback(
                $lines,
                $i,
                $end + 1,
                $base,
                "Malformed table: text in a column margin.");
        }
        $out[] = simpleRowNode($r, $cols, $base, $col, $nest);
        $nest.nodes = addCount($nest.nodes, $out[len($out) - 1]);
        if ($headSep >= 0 and $r.first < $headSep) {
            $headerRows = $headerRows + 1;
        }
    }
    if ($end + 1 < $n and len($lines[$end + 1]) > 0) {
        return Step{
            nodes: [
                tableOf($out, $headerRows),
                diagNode("warning", $base + $end + 1, "Blank line required after table.")
            ],
            next: $end + 1
        };
    }
    return oneStep(tableOf($out, $headerRows), $end + 1);
}

func minInt(a as int, b as int) {
    if ($a < $b) {
        return $a;
    }
    return $b;
}

# columnsOf reads the columns off a border line: each run of `=` is one.
func columnsOf(border as string) {
    def out as list of Span init [];
    def cs as list of string init strings.chars($border);
    def k as int init 0;
    while ($k < len($cs)) {
        if ($cs[$k] != "=") {
            $k = $k + 1;
            continue;
        }
        def from as int init $k;
        while ($k < len($cs) and $cs[$k] == "=") {
            $k = $k + 1;
        }
        $out[] = Span{start: $from, stop: $k};
    }
    return $out;
}

func oneColumnEach(cols as list of Span) {
    def out as list of Span init [];
    for (def k in 0..len($cols)) {
        $out[] = Span{start: $k, stop: $k + 1};
    }
    return $out;
}

# spanGroups reads a `-` span line into column groups (column index ranges).
# Each run of `-` must start at a column's start and end at a column's end (the
# last column's end is open). An empty result means it does not line up.
func spanGroups(line as string, cols as list of Span) {
    def out as list of Span init [];
    def last as int init len($cols) - 1;
    # Runs and columns both go left to right, so one walk over the columns
    # finds them all.
    def k as int init 0;
    for (def run in columnsOf(strings.replace($line, "-", "="))) {
        while ($k < $last and $cols[$k].start < $run.start) {
            $k = $k + 1;
        }
        if ($cols[$k].start != $run.start) {
            return [];
        }
        def a as int init $k;
        while ($k < $last and $cols[$k].stop < $run.stop) {
            $k = $k + 1;
        }
        if ($cols[$k].stop != $run.stop and not ($k == $last and $run.stop >= $cols[$k].stop)) {
            return [];
        }
        $out[] = Span{start: $a, stop: $k + 1};
    }
    def next as int init 0;
    for (def gr in $out) {
        if ($gr.start != $next) {
            return [];
        }
        $next = $gr.stop;
    }
    if ($next != len($cols)) {
        return [];
    }
    return $out;
}

# groupText cuts one row line down to a column group's text: from its first
# column's start to its last column's end (the end of the line in the last
# column).
func groupText(l as string, cols as list of Span, gr as Span) {
    def from as int init $cols[$gr.start].start;
    if (len($l) <= $from) {
        return "";
    }
    if ($gr.stop == len($cols)) {
        return strings.trimRight($l[$from..]);
    }
    return strings.trimRight($l[$from..minInt(len($l), $cols[$gr.stop - 1].stop)]);
}

# marginText is true when a row has text between its cells, where only spaces
# may go.
func marginText(r as SimpleRow, cols as list of Span) {
    for (def l in $r.lines) {
        for (def k in 0..len($r.groups) - 1) {
            def from as int init $cols[$r.groups[$k].stop - 1].stop;
            if ($from >= len($l)) {
                break;
            }
            def upto as int init minInt(len($l), $cols[$r.groups[$k + 1].start].start);
            if ($from < $upto and strings.trim($l[$from..$upto]) != "") {
                return true;
            }
        }
        if (len($l) > 0 and $cols[0].start > 0 and
            strings.trim($l[..minInt(len($l), $cols[0].start)]) != "") {
            return true;
        }
    }
    return false;
}

func simpleRowNode(r as SimpleRow, cols as list of Span, base as int, col as int, nest as Nest) {
    def row as doctree.Node init mk("row");
    # A row starts at its first column.
    $row.line = $base + $r.first;
    $row.col = $col + $cols[0].start + 1;
    for (def gr in $r.groups) {
        def text as list of string init [];
        for (def l in $r.lines) {
            $text[] = groupText($l, $cols, $gr);
        }
        $row.children[] = spanCell(
            cellNode($text, $base + $r.first, $col + $cols[$gr.start].start, $nest),
            $gr.stop - $gr.start,
            1);
        $nest.nodes = addCount($nest.nodes, $row.children[len($row.children) - 1]);
    }
    return $row;
}
