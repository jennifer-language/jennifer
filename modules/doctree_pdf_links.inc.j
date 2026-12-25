# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# doctree_pdf_links.inc.j - links in PDF output (M31.23). Included (textual
# splice) into doctree.j; it declares no `use` of its own and relies on the
# includer's imports (pdf, html, maps, strings) and helpers (Node, Layout,
# IWord, roleForInline, fragmentId, linkScan). Private to the doctree module.
#
# A link's words carry its target through the inline layout: a URL that
# passes `html.safeUrl` becomes a URI annotation, a `#id` (a link, a `ref`, a
# note reference, a note's back link) a GoTo to the named destination `id`.
# Every node with an `id` waits in `Layout.anchors` until the layout places
# the next line, and lands there as a destination. A GoTo whose name never
# landed is taken off its page when the layout is done, so its text stays
# plain, and the reference is reported.

# One run of inline content the layout sets: a node's text (`text`, as
# inlineText has it; `brk` for a hard line break) drawn in one font role, the
# link it belongs to (`link` 0 for none) with its URI or destination, and the
# ids that land at its first word.
def struct IRun {
    text as string,
    brk as bool,
    role as string,
    uri as string,
    dest as string,
    link as int,
    anchors as list of string
};

# What inlineRuns builds: the runs, the last link number used, and ids still
# waiting for a run to land with.
def struct IRuns {
    runs as list of IRun,
    seq as int,
    anchors as list of string
};

# pdfDest is the destination a link, `ref` or note reference jumps to: the id
# of its `#id` URL ("" for none, and for a bare `#`).
func pdfDest(n as Node) as string {
    if (len($n.url) > 1 and strings.startsWith($n.url, "#")) {
        return fragmentId($n.url[1..]);
    }
    return "";
}

# pdfUri is the URL a link opens: one leaving the document that passes
# `html.safeUrl`, as `renderHtml` takes it; "" for none.
func pdfUri(n as Node) as string {
    if ($n.kind != "link" or $n.url == "" or strings.startsWith($n.url, "#")) {
        return "";
    }
    if (html.safeUrl($n.url) != $n.url) {
        return "";
    }
    return $n.url;
}

# isPdfLink reports whether the layout makes `n` a link of its own: a link,
# a resolved `ref`, a note reference.
func isPdfLink(n as Node) as bool {
    return $n.kind == "link" or ($n.kind == "ref" and $n.url != "") or
        $n.kind == "footnote_ref" or $n.kind == "citation_ref";
}

# holdsRuns reports whether a subtree holds a link or a line break the layout
# draws.
func holdsRuns(n as Node) as bool {
    for (def c in $n.children) {
        if ($c.kind == "line_break" or isPdfLink($c) or holdsRuns($c)) {
            return true;
        }
    }
    return false;
}

# hasIds reports whether `n` or a node under it has an `id`: the check that
# spares the common subtree without one a list.
func hasIds(n as Node) as bool {
    if (maps.has($n.attrs, "id")) {
        return true;
    }
    for (def c in $n.children) {
        if (hasIds($c)) {
            return true;
        }
    }
    return false;
}

# treeIds is the `id` of `n` and of every node under it, in document order.
func treeIds(n as Node) as list of string {
    def out as list of string init [];
    if (maps.has($n.attrs, "id") and $n.attrs["id"] != "") {
        $out[] = $n.attrs["id"];
    }
    for (def c in $n.children) {
        if (hasIds($c)) {
            for (def id in treeIds($c)) {
                $out[] = $id;
            }
        }
    }
    return $out;
}

# inlineRuns splits inline nodes into the runs the layout sets. A link is one
# run in the role around it; a styled node holding a link is opened, its
# children set in its role (the outer role wins, as for any nested style); any
# other node is one run, as before. `role` is the role imposed from outside
# ("" for each node's own).
func inlineRuns(nodes as list of Node, role as string, acc as IRuns) as IRuns {
    def out as IRuns init $acc;
    for (def n in $nodes) {
        def r as string init $role;
        if ($r == "") {
            $r = roleForInline($n);
        }
        def link as bool init isPdfLink($n);
        if (not $link and $n.kind != "line_break" and holdsRuns($n)) {
            if (maps.has($n.attrs, "id") and $n.attrs["id"] != "") {
                $out.anchors[] = $n.attrs["id"];
            }
            def inner as string init $role;
            if ($inner == "" and roleForInline($n) != "body") {
                $inner = roleForInline($n);
            }
            $out = inlineRuns($n.children, $inner, $out);
            continue;
        }
        def run as IRun init IRun{
            text: "",
            brk: $n.kind == "line_break",
            role: $r,
            uri: "",
            dest: "",
            link: 0,
            anchors: $out.anchors
        };
        if (not $run.brk) {
            $run.text = inlineText($n);
        }
        if (hasIds($n)) {
            for (def id in treeIds($n)) {
                $run.anchors[] = $id;
            }
        }
        $out.anchors = [];
        if ($link) {
            $run.uri = pdfUri($n);
            $run.dest = pdfDest($n);
            if ($run.uri != "" or $run.dest != "") {
                $out.seq = $out.seq + 1;
                $run.link = $out.seq;
            }
        }
        $out.runs[] = $run;
    }
    return $out;
}

# pendIds queues the `id` of `n` to land with the next line placed.
func pendIds(state as Layout, n as Node) {
    if (maps.has($n.attrs, "id") and $n.attrs["id"] != "") {
        $state.anchors[] = $n.attrs["id"];
    }
    return $state;
}

# pendTree queues the ids of `n` and every node under it: a node drawn as
# plain text (a heading, a table row) has no place for the ones inside it.
func pendTree(state as Layout, n as Node) {
    if (not hasIds($n)) {
        return $state;
    }
    for (def id in treeIds($n)) {
        $state.anchors[] = $id;
    }
    return $state;
}

# landAnchors makes every queued id a destination at the pen: the top of the
# line about to be placed, on the page being built.
func landAnchors(state as Layout) {
    if (len($state.anchors) == 0) {
        return $state;
    }
    for (def id in $state.anchors) {
        $state.dests[] = pdf.NamedDest{name: $id, page: $state.pageNo, y: $state.y};
    }
    $state.anchors = [];
    return $state;
}

# linkOp is the annotation over one line's piece of a link, from `x0` to `x1`
# on the line of `baseline`: the box covers the descenders and the ascenders.
func linkOp(w as IWord, x0 as int, x1 as int, baseline as int, size as int) as pdf.DrawOp {
    def y as int init $baseline - $size // 4;
    def h as int init $size + $size // 4;
    if ($w.dest != "") {
        return pdf.DrawOp.GoTo{x: $x0, y: $y, width: $x1 - $x0, height: $h, dest: $w.dest};
    }
    return pdf.DrawOp.Link{x: $x0, y: $y, width: $x1 - $x0, height: $h, uri: $w.uri};
}

# The destinations a layout landed, the first of each name kept, in order
# for `pdf.destinations` and as a set.
def struct DestSet {
    dests as list of pdf.NamedDest,
    names as map of string to bool
};

# uniqueDests keeps the first destination of each name: of two nodes with one
# `id` the first is the target, as in HTML.
func uniqueDests(dests as list of pdf.NamedDest) as DestSet {
    def out as DestSet init DestSet{dests: [], names: {}};
    for (def d in $dests) {
        if (not maps.has($out.names, $d.name)) {
            $out.names[$d.name] = true;
            $out.dests[] = $d;
        }
    }
    return $out;
}

# Pages with their dead links taken off, and where the annotations after
# the first one taken off moved (for the tagged layout's references).
def struct Pruned {
    pages as list of pdf.Page,
    moved as map of string to int
};

# pruneLinks takes off every GoTo whose destination never landed, so its
# text reads as plain text. `moved` maps "page annot" of each annotation
# after the first one taken off on its page to its new index, -1 for one
# taken off; any other keeps its index.
func pruneLinks(pages as list of pdf.Page, names as map of string to bool) as Pruned {
    def out as Pruned init Pruned{pages: [], moved: {}};
    def p as int init 0;
    for (def pg in $pages) {
        def keep as list of pdf.LinkAnnot init [];
        def changed as bool init false;
        def i as int init 0;
        for (def a in $pg.annots) {
            if ($a.dest != "" and not maps.has($names, $a.dest)) {
                $changed = true;
                $out.moved["{$p} {$i}"] = -1;
            } else {
                if ($changed) {
                    $out.moved["{$p} {$i}"] = len($keep);
                }
                $keep[] = $a;
            }
            $i = $i + 1;
        }
        if ($changed) {
            $pg.annots = $keep;
        }
        $out.pages[] = $pg;
        $p = $p + 1;
    }
    return $out;
}

# unresolvedLinks lists every reference of the tree (a `#id` link, a `ref`, a
# note reference, a note's back link) whose id landed nowhere, as
# `checkLinks` reports a missing target, in document order.
func unresolvedLinks(doc as Node, names as map of string to bool) as list of LinkIssue {
    if (not hasDeadRef($doc, $names)) {
        return [];
    }
    return deadRefs($doc, LinkAt{pointer: "/root", line: 0, col: 0}, "/root", $names);
}

# hasDeadRef reports whether the subtree holds a reference whose id landed
# nowhere: the walk without the pointers, for the usual tree with none.
func hasDeadRef(n as Node, names as map of string to bool) as bool {
    if ($n.url != "" or maps.has($n.attrs, "backref")) {
        def target as string init linkTarget($n);
        if ($target != "" and not maps.has($names, $target)) {
            return true;
        }
    }
    for (def c in $n.children) {
        if (hasDeadRef($c, $names)) {
            return true;
        }
    }
    return false;
}

# deadRefs is unresolvedLinks for the subtree `n` at `pointer`, under a parent
# at `parent`.
func deadRefs(
    n as Node,
    parent as LinkAt,
    pointer as string,
    names as map of string to bool) as list of LinkIssue {
    def out as list of LinkIssue init [];
    def at as LinkAt init linkHere($n, $parent, $pointer);
    def target as string init linkTarget($n);
    if ($target != "" and not maps.has($names, $target)) {
        $out[] = linkIssue($at, $n.kind, $target, "missing");
    }
    def i as int init 0;
    for (def c in $n.children) {
        if (hasDeadRef($c, $names)) {
            for (def r in deadRefs($c, $at, $pointer + "/children/{$i}", $names)) {
                $out[] = $r;
            }
        }
        $i = $i + 1;
    }
    return $out;
}
