# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# doc_write_shared.inc.j - what the Markdown / MyST and the reST writer share:
# taking the losses of a pass out of a tree, and what a reader derives of
# footnotes. Spliced into markdown.j, myst.j and rst.j via `include`; it
# declares no `use` of its own and relies on the includer's imports
# (`strings`, `regex`, `convert`, `lists`, `maps`, the `doctree` alias).
# Every name here starts with `wd`.

# How many losses one pass collects before it stops.
def const WD_LOSS_BATCH as int init 4096;
# How often a write under "drop" starts again because its output read back
# differently, with nothing left it can name as a loss.
def const WD_RETRIES as int init 32;

# --- taking members out ------------------------------------------------------

# A tree less its losses; `empty` when the root itself is one.
def struct WdDropped {
    tree as doctree.Node,
    empty as bool
};

# wdDropAll is the tree without the members the pointers `ats` name, not
# normalized. A pointer above another one is left for the next pass: what is
# left once the lower one is gone may be writable. A member already at its zero
# takes its node with it.
func wdDropAll(t as doctree.Node, ats as list of string) as WdDropped {
    # The pointers above a loss, and per node the members lost ("" the node).
    def above as map of string to bool init {};
    for (def at in $ats) {
        def cut as int init strings.lastIndexOf($at, "/");
        while ($cut > 0 and not maps.has($above, $at[..$cut])) {
            $above[$at[..$cut]] = true;
            $cut = strings.lastIndexOf($at[..$cut], "/");
        }
    }
    def lost as map of string to list of string init {};
    for (def at in $ats) {
        if (maps.has($above, $at)) {
            continue;
        }
        if ($at == "/root") {
            return WdDropped{tree: $t, empty: true};
        }
        def holder as string init wdHolder($at);
        if (not maps.has($lost, $holder)) {
            $lost[$holder] = [];
        }
        $lost[$holder][] = $at[len($holder)..];
    }
    def out as doctree.Node init $t;
    if (maps.has($lost, "/root")) {
        $out = wdDropMembers($out, $lost["/root"]);
        if ($out == $t and $t.kind != "document") {
            return WdDropped{tree: $t, empty: true};
        }
    }
    return WdDropped{tree: wdDropBelow($out, "/root", $lost, $above), empty: false};
}

# wdDropMembers is a node without the members `parts` name, pointers relative to
# it.
func wdDropMembers(n as doctree.Node, parts as list of string) as doctree.Node {
    for (def p in $parts) {
        $n = doctree.dropAt($n, "/root" + $p);
    }
    return $n;
}

# wdDropBelow is the node at `at` with the losses below it taken out: a child
# lost goes, one with a member lost stays without it, or goes too when that
# member already was at its zero.
func wdDropBelow(
    n as doctree.Node,
    at as string,
    lost as map of string to list of string,
    above as map of string to bool) as doctree.Node {
    if (not maps.has($above, $at + "/children")) {
        return $n;
    }
    def kids as list of doctree.Node init [];
    for (def k in 0..len($n.children)) {
        def here as string init $at + "/children/{$k}";
        def parts as list of string init maps.get($lost, $here, []);
        if (lists.contains($parts, "")) {
            continue;
        }
        def c as doctree.Node init $n.children[$k];
        if (len($parts) > 0) {
            $c = wdDropMembers($c, $parts);
            if ($c == $n.children[$k]) {
                continue;
            }
        }
        $kids[] = wdDropBelow($c, $here, $lost, $above);
    }
    $n.children = $kids;
    return $n;
}

# wdHolder is the pointer of the node holding the member `at` names: `at` up
# to its last child step ("/root" when there is none).
func wdHolder(at as string) as string {
    def m as list of regex.Match init regex.findAll('/children/[0-9]+', $at);
    if (len($m) == 0) {
        return "/root";
    }
    return $at[..$m[len($m) - 1].end];
}

# wdDropDifference is the tree without the member at which it read back
# differently. When the output held more there than the tree does, what is
# before it was read as more than it is, and goes.
func wdDropDifference(t as doctree.Node, at as string) as WdDropped {
    def out as WdDropped init wdDropAll($t, [$at]);
    if ($out.empty or $out.tree != $t) {
        return $out;
    }
    def cut as int init strings.lastIndexOf($at, "/children/");
    if ($cut < 0) {
        return $out;
    }
    def step as string init $at[$cut + len("/children/")..];
    if (not regex.matches('^[1-9][0-9]*$', $step)) {
        return wdDropAll($t, [$at[..$cut]]);
    }
    def prev as int init convert.toInt($step) - 1;
    return wdDropAll($t, [$at[..$cut] + "/children/{$prev}"]);
}

# wdNode is a new node of a kind with its text.
func wdNode(kind as string, text as string) as doctree.Node {
    def n as doctree.Node;
    $n.kind = $kind;
    $n.text = $text;
    return $n;
}

# wdSpaced is inline content, at any depth, with a space for each line break
# between two other nodes of a run, and without the ones at its ends.
func wdSpaced(ns as list of doctree.Node) as list of doctree.Node {
    def out as list of doctree.Node init [];
    def due as bool init false;
    for (def c in $ns) {
        if ($c.kind == "line_break") {
            $due = len($out) > 0;
            continue;
        }
        if ($due) {
            $out[] = wdNode("text", " ");
            $due = false;
        }
        if (len($c.children) > 0) {
            $c.children = wdSpaced($c.children);
        }
        $out[] = $c;
    }
    return $out;
}

# --- notes -------------------------------------------------------------------

# wdHasNotes reports whether a note or a reference to one sits in the tree.
func wdHasNotes(n as doctree.Node) as bool {
    for (def c in $n.children) {
        if (lists.contains(["footnote", "footnote_ref", "citation", "citation_ref"], $c.kind) or
            (len($c.children) > 0 and wdHasNotes($c))) {
            return true;
        }
    }
    return false;
}

# wdUnlinked is the tree without what a reader derives of notes: the `id` and
# `backref` of a note, and the `id` and the `url` of a reference to it. A
# reference whose `url` is not that of a note with its label keeps it.
func wdUnlinked(t as doctree.Node) as doctree.Node {
    if (not wdHasNotes($t)) {
        return $t;
    }
    def notes as map of string to bool init {};
    $notes = wdNoteUrls($t, $notes);
    return wdUnlinkedBelow($t, $notes);
}

# wdNoteUrls adds the label and url of each note under `n` to `into`. Call it as
# `$notes = wdNoteUrls($t, $notes);`.
func wdNoteUrls(n as doctree.Node, into as map of string to bool) as map of string to bool { # lint-disable: L205
    for (def c in $n.children) {
        if ($c.kind == "footnote" or $c.kind == "citation") {
            $into[doctree.attr($c, "label") + "\n#" + doctree.attr($c, "id")] = true;
        }
        if (len($c.children) > 0) {
            $into = wdNoteUrls($c, $into);
        }
    }
    return $into;
}

# wdOnly is a node's attributes without those `names` name.
func wdOnly(attrs as map of string to string, names as list of string) as map of string to string {
    def out as map of string to string init {};
    for (def k in $attrs) {
        if (not lists.contains($names, $k)) {
            $out[$k] = $attrs[$k];
        }
    }
    return $out;
}

func wdUnlinkedBelow(n as doctree.Node, notes as map of string to bool) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "footnote_ref" or $c.kind == "citation_ref") {
            if (maps.has($notes, $c.text + "\n" + $c.url)) {
                $c.url = "";
            }
            $c.attrs = wdOnly($c.attrs, ["id"]);
        } elseif ($c.kind == "footnote" or $c.kind == "citation") {
            $c.attrs = wdOnly($c.attrs, ["id", "backref"]);
        }
        if (len($c.children) == 0) {
            $kids[] = $c;
        } else {
            $kids[] = wdUnlinkedBelow($c, $notes);
        }
    }
    $n.children = $kids;
    return $n;
}

# The notes of a tree in document order, and where each is found: by its url
# and by its label (the first of two with the same).
def struct WdNotes {
    all as list of doctree.Node,
    byUrl as map of string to int,
    byLabel as map of string to int
};

# wdAddNote is `ns` with one more note. Call it as `$ns = wdAddNote($ns, $n);`.
func wdAddNote(ns as WdNotes, n as doctree.Node) as WdNotes { # lint-disable: L205
    def k as int init len($ns.all);
    def url as string init "#" + doctree.attr($n, "id");
    if ($url != "#" and not maps.has($ns.byUrl, $url)) {
        $ns.byUrl[$url] = $k;
    }
    def label as string init doctree.attr($n, "label");
    if (not maps.has($ns.byLabel, $label)) {
        $ns.byLabel[$label] = $k;
    }
    $ns.all[] = $n;
    return $ns;
}

# wdNoteOf is the index of the note a reference names: by its url, else by its
# label; -1 for none.
func wdNoteOf(ns as WdNotes, ref as doctree.Node) as int {
    if (maps.has($ns.byUrl, $ref.url)) {
        return $ns.byUrl[$ref.url];
    }
    return maps.get($ns.byLabel, $ref.text, -1);
}

# --- reading back ------------------------------------------------------------

# wdDiffers is where the tree read back from a write differs from the tree
# written ("" for nowhere), what a reader derives of notes aside.
func wdDiffers(t as doctree.Node, back as doctree.Node) as string {
    def want as doctree.Node init $t;
    if ($t.kind != "document") {
        def root as doctree.Node init wdNode("document", "");
        $root.children[] = $t;
        $want = $root;
    }
    return doctree.difference(wdUnlinked($want), doctree.normalize(wdUnlinked($back)));
}

# wdOwn is a pointer of wdDiffers as one into the tree itself: a lone block was
# compared as a document's child.
func wdOwn(t as doctree.Node, at as string) as string {
    if ($t.kind == "document") {
        return $at;
    }
    def first as string init "/root/children/0/";
    if (strings.startsWith($at, $first)) {
        return "/root/" + $at[len($first)..];
    }
    return "/root";
}

# wdParagraphs is a body with each run of inline nodes a paragraph; `inline`
# tells them.
func wdParagraphs(
    kids as list of doctree.Node,
    inline as func(doctree.Node) as bool) as list of doctree.Node {
    def out as list of doctree.Node init [];
    def open as bool init false;
    for (def c in $kids) {
        if (not $inline($c)) {
            $open = false;
            $out[] = $c;
            continue;
        }
        if (not $open) {
            $out[] = wdNode("paragraph", "");
            $open = true;
        }
        $out[len($out) - 1].children[] = $c;
    }
    return $out;
}
