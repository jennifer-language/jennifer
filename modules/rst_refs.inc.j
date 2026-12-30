# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.27.0
#
# rst_refs.inc.j - the reference pass of the rst module: hyperlink targets and
# references, footnotes, citations and substitutions. Included (textual splice)
# into rst.j; it declares no `use` of its own and relies on the includer's
# imports and helpers. Private to the rst module.
#
# The block and inline parsers leave placeholders in the tree, because a
# reference can come before its target:
#
#   rst_ref     an inline reference: `lang` says which kind ("named", "anon",
#               "embedded", "embedded_anon", "alias", "footnote", "citation",
#               "subst"), `text` the (normalised) name, `url` an embedded URI,
#               `children` the link text, `title` the name an "alias"
#               defines, attrs `raw` (its source text) and `suffix` (a
#               substitution's `_` / `__`)
#   rst_target  a hyperlink target: `lang` "external" / "indirect" / "internal"
#               / "anon_external" / "anon_indirect", `text` the normalised
#               name, `title` the name as written, `url` the URI or refname
#   rst_subst   a substitution definition: `text` the name, `children` the
#               replacement
#   rst_itarget an inline target (_`text`): `text` the name as written
#
# and footnote / citation definitions carry attrs `rst-kind` ("manual",
# "auto", "autolabel", "symbol", "citation") and `rst-name`.
#
# A placeholder is named by its key, the path of child indexes that leads to
# it (`childKey`). `collect` and `resolveKids` walk the same tree, so they
# agree on it, and no two placeholders share one.
#
# `collect` walks the tree once in document order and records all of that in a
# Refs value; `finishRefs` numbers footnotes and pairs anonymous references with
# anonymous targets; `resolveKids` rebuilds the tree with every placeholder
# replaced by a link, a note reference, a substitution or a diagnostic.

# The footnote symbols, in docutils' order. Past ten, a symbol repeats.
def const FOOTNOTE_SYMBOLS as list of string init [
    "*",
    "†",
    "‡",
    "§",
    "¶",
    "#",
    "♠",
    "♥",
    "♦",
    "♣"
];

# How deep substitutions may nest (a replacement that uses a substitution), and
# how long a chain of indirect targets may be, before it counts as a loop.
def const MAX_SUBST_DEPTH as int init 8;
def const MAX_INDIRECT as int init 20;
# How many characters the substitutions and the target URLs written in for
# references may add up to, and the labels of symbol footnotes: each reference
# repeats its text or URL and a symbol label grows with its number, so a short
# source could otherwise stand for a document of any size.
def const MAX_EXPANDED as int init 16777216;

def struct FootDef {
    key as string,
    kind as string,
    name as string,
    line as int
};

def struct FootRef {
    key as string,
    name as string,
    line as int
};

def struct Refs {
    count as int,
    # explicit targets: normalised name -> URI, "#id", or "=" + a refname
    named as map of string to string,
    # implicit targets (section titles): normalised name -> "#id"
    implicit as map of string to string,
    anonTargets as list of string,
    anonTargetLines as list of int,
    anonRefs as list of string,
    anonRefLines as list of int,
    # how many references resolve each normalised name
    nameUses as map of string to int,
    footDefs as list of FootDef,
    footRefs as list of FootRef,
    citations as map of string to string,
    substs as map of string to list of doctree.Node,
    # a definition's key, and its name by its lowercased name
    substKeys as map of string to string,
    substLower as map of string to string,
    diags as list of Diagnostic,
    # the ids taken, the next suffix to try for a taken one, the last id
    # `reserveId` gave, and the ids given by key
    ids as map of string to bool,
    idNext as map of string to int,
    lastId as string,
    idByKey as map of string to string,
    # filled in by finishRefs
    anonByKey as map of string to string,
    noteByKey as map of string to string,
    noteLabelByKey as map of string to string,
    refIdByKey as map of string to string,
    backrefByKey as map of string to string
};

func newRefs() {
    def r as Refs;
    return $r;
}

# normName is docutils' reference-name normalisation: case-insensitive, with
# runs of whitespace taken as one space.
func normName(s as string) {
    return regex.replace('\s+', strings.lower(strings.trim($s)), " ");
}

func refDiag( # lint-disable: L205
    refs as Refs,
    severity as string,
    line as int,
    message as string) {
    $refs.diags[] = Diagnostic{severity: $severity, line: $line, message: $message};
    return $refs;
}

func childKey(parent as string, k as int) as string {
    return "{$parent}.{$k}";
}

# reserveId takes the id `base`, or when that is taken `base` with the first
# free number from 2 on, as sections are numbered; the id is `$refs.lastId`.
# Call it as `$refs = reserveId($refs, base);`.
func reserveId(refs as Refs, base as string) { # lint-disable: L205
    def id as string init $base;
    if (maps.has($refs.ids, $base)) {
        def n as int init 2;
        if (maps.has($refs.idNext, $base)) {
            $n = $refs.idNext[$base];
        }
        while (maps.has($refs.ids, "{$base}-{$n}")) {
            $n = $n + 1;
        }
        $id = "{$base}-{$n}";
        $refs.idNext[$base] = $n + 1;
    }
    $refs.ids[$id] = true;
    $refs.lastId = $id;
    return $refs;
}

# seedIds takes the ids the sections have, which are given before any other.
# Call it as `$refs = seedIds($refs, doc);`.
func seedIds(refs as Refs, doc as doctree.Node) { # lint-disable: L205
    for (def k in 0..len($doc.children)) {
        if (maps.has($doc.children[$k].attrs, "id")) {
            $refs.ids[$doc.children[$k].attrs["id"]] = true;
        }
    }
    return $refs;
}

func isPlaceholder(kind as string) {
    return $kind == "rst_target" or $kind == "rst_subst" or $kind == "rst_diag";
}

# --- collecting -------------------------------------------------------

# collect records the targets, references, notes and substitutions under a node
# in document order; `key` is the node's own key. Call it as
# `$refs = collect($refs, node, key);`.
func collect(refs as Refs, n as doctree.Node, key as string) { # lint-disable: L205
    # Internal targets (`.. _name:`) waiting for the element they point at.
    def pending as list of string init [];
    def pendingLines as list of int init [];
    def pendingKey as string init "";
    for (def k in 0..len($n.children)) {
        def kind as string init $n.children[$k].kind;
        if ($kind == "rst_target" and $n.children[$k].lang == "internal") {
            if (len($pending) == 0) {
                $pendingKey = childKey($key, $k);
            }
            $pending[] = $n.children[$k].title;
            $pendingLines[] = $n.children[$k].level;
            $refs.count = $refs.count + 1;
            continue;
        }
        if (len($pending) > 0 and $kind == "rst_target") {
            # Targets chained to one with a URI or a name share it.
            def uri as string init $n.children[$k].url;
            if (strings.endsWith($n.children[$k].lang, "indirect")) {
                $uri = "=" + $uri;
            }
            $refs = addPending($refs, $pending, $pendingLines, $uri);
            $pending = [];
            $pendingLines = [];
        }
        if (len($pending) > 0 and not isPlaceholder($kind)) {
            if (maps.has($n.children[$k].attrs, "id")) {
                $refs.lastId = $n.children[$k].attrs["id"];
            } else {
                $refs = reserveId($refs, targetId($pending[0]));
            }
            $refs.idByKey[$pendingKey] = $refs.lastId;
            $refs = addPending($refs, $pending, $pendingLines, "#" + $refs.lastId);
            $pending = [];
            $pendingLines = [];
        }
        if (len($n.children[$k].children) == 0 and not strings.startsWith($kind, "rst_") and
            $kind != "footnote" and $kind != "citation") {
            # A plain leaf (text, code) holds nothing to collect.
            continue;
        }
        $refs = collectOne($refs, $n.children[$k], childKey($key, $k));
    }
    if (len($pending) > 0) {
        $refs = reserveId($refs, targetId($pending[0]));
        $refs.idByKey[$pendingKey] = $refs.lastId;
        $refs = addPending($refs, $pending, $pendingLines, "#" + $refs.lastId);
    }
    return $refs;
}

# targetId is the id an internal target `.. _name:` gives the element after
# it. The writer writes an id as a target named by the id, so it holds an id
# to this rule too: only an id it gives back is written.
func targetId(name as string) as string {
    return slugOf($name);
}

# addPending gives the internal targets `names` the target they turned out to
# have: the id of the element after them, or the next target's own.
func addPending( # lint-disable: L205
    refs as Refs,
    names as list of string,
    lines as list of int,
    target as string) {
    for (def k in 0..len($names)) {
        $refs = addNamed($refs, normName($names[$k]), $target, $lines[$k]);
    }
    return $refs;
}

func addNamed(refs as Refs, name as string, target as string, line as int) { # lint-disable: L205
    if (maps.has($refs.named, $name) and $refs.named[$name] != $target) {
        $refs = refDiag(
            $refs,
            "warning",
            $line,
            "Duplicate explicit target name: \"" + $name + "\".");
        return $refs;
    }
    $refs.named[$name] = $target;
    return $refs;
}

# collectOne records one node (and, through collect, everything under it).
func collectOne(refs as Refs, c as doctree.Node, key as string) { # lint-disable: L205
    match ($c.kind) {
        when "rst_target" {
            $refs.count = $refs.count + 1;
            $refs = addTarget($refs, $c);
            return $refs;
        }
        when "rst_subst" {
            $refs.count = $refs.count + 1;
            if (maps.has($refs.substs, $c.text)) {
                $refs = refDiag(
                    $refs,
                    "warning",
                    $c.level,
                    "Duplicate substitution definition name: \"" + $c.text + "\".");
            } else {
                $refs.substs[$c.text] = $c.children;
                $refs.substKeys[$c.text] = $key;
                if (not maps.has($refs.substLower, strings.lower($c.text))) {
                    $refs.substLower[strings.lower($c.text)] = $c.text;
                }
            }
        }
        when "rst_ref" {
            $refs.count = $refs.count + 1;
            $refs = addRef($refs, $c, $key);
        }
        when "rst_itarget" {
            $refs.count = $refs.count + 1;
            $refs = reserveId($refs, targetId($c.text));
            $refs.idByKey[$key] = $refs.lastId;
            $refs = addNamed($refs, normName($c.text), "#" + $refs.lastId, $c.level);
        }
        when "heading" {
            def name as string init normName(doctree.text($c));
            if (maps.has($c.attrs, "id") and not maps.has($refs.implicit, $name)) {
                $refs.implicit[$name] = "#" + $c.attrs["id"];
            }
        }
        when "footnote", "citation" {
            if (maps.has($c.attrs, "rst-kind")) {
                $refs.count = $refs.count + 1;
                $refs = addNote($refs, $c, $key);
            }
        }
    }
    if (len($c.children) > 0) {
        $refs = collect($refs, $c, $key);
    }
    return $refs;
}

func addTarget(refs as Refs, t as doctree.Node) { # lint-disable: L205
    match ($t.lang) {
        when "external" { $refs = addNamed($refs, $t.text, $t.url, $t.level); }
        when "indirect" { $refs = addNamed($refs, $t.text, "=" + $t.url, $t.level); }
        when "anon_external" {
            $refs.anonTargets[] = $t.url;
            $refs.anonTargetLines[] = $t.level;
        }
        when "anon_indirect" {
            $refs.anonTargets[] = "=" + $t.url;
            $refs.anonTargetLines[] = $t.level;
            $refs = countUse($refs, $t.url);
        }
    }
    return $refs;
}

# countUse counts a reference to a name, for checkExpansion.
func countUse(refs as Refs, name as string) { # lint-disable: L205
    if (maps.has($refs.nameUses, $name)) {
        $refs.nameUses[$name] = $refs.nameUses[$name] + 1;
    } else {
        $refs.nameUses[$name] = 1;
    }
    return $refs;
}

func addRef(refs as Refs, r as doctree.Node, key as string) { # lint-disable: L205
    match ($r.lang) {
        when "named" { $refs = countUse($refs, $r.text); }
        when "alias" {
            $refs = countUse($refs, $r.text);
            # `text <name_>`_ also defines "text" (with `__` it does not).
            if ($r.title != "" and $r.title != $r.text) {
                $refs = addNamed($refs, $r.title, "=" + $r.text, $r.level);
            }
        }
        when "anon" {
            $refs.anonRefs[] = $key;
            $refs.anonRefLines[] = $r.level;
        }
        when "embedded" {
            # `text <uri>`_ also defines "text" as a target (with `__` it does not).
            $refs = addNamed($refs, $r.text, $r.url, $r.level);
        }
        when "footnote" { $refs.footRefs[] = FootRef{key: $key, name: $r.text, line: $r.level}; }
        when "subst" {
            if ($r.attrs["suffix"] == "_") {
                $refs = countUse($refs, normName($r.text));
            }
            if ($r.attrs["suffix"] == "__") {
                $refs.anonRefs[] = $key;
                $refs.anonRefLines[] = $r.level;
            }
        }
    }
    return $refs;
}

func addNote(refs as Refs, c as doctree.Node, key as string) { # lint-disable: L205
    def kind as string init $c.attrs["rst-kind"];
    def name as string init $c.attrs["rst-name"];
    if ($kind == "citation") {
        def norm as string init normName($name);
        $refs = reserveId($refs, "citation-" + slugOf($name));
        $refs.noteByKey[$key] = $refs.lastId;
        if (maps.has($refs.citations, $norm)) {
            $refs = refDiag(
                $refs,
                "warning",
                $c.line,
                "Duplicate citation label: \"" + $name + "\".");
        } else {
            $refs.citations[$norm] = $refs.lastId;
        }
        return $refs;
    }
    $refs.footDefs[] = FootDef{key: $key, kind: $kind, name: $name, line: $c.line};
    return $refs;
}

# --- numbering and pairing -----------------------------------------------

func symbolLabel(k as int) {
    return strings.replicate(FOOTNOTE_SYMBOLS[$k % 10], $k // 10 + 1);
}

# nextFreeNumber is the smallest footnote number from `from` on that no
# footnote has taken yet.
func nextFreeNumber(used as map of string to bool, from as int) {
    def k as int init $from;
    while (maps.has($used, "{$k}")) {
        $k = $k + 1;
    }
    return $k;
}

# finishRefs numbers the footnotes the way docutils does - manual numbers stay,
# auto-numbered ones (`[#]`, `[#label]`) take the next free number in document
# order, symbol ones (`[*]`) the next symbol - then matches every footnote
# reference to its note, gives each reference an id and each note a link back to
# its first reference, and pairs anonymous references with anonymous targets in
# order. Call it as `$refs = finishRefs($refs);`.
func finishRefs(refs as Refs) { # lint-disable: L205
    # A loop over a field of `$refs` would have every call that changes `$refs`
    # in it copy the whole value.
    def defs as list of FootDef init $refs.footDefs;
    def used as map of string to bool init {};
    for (def d in $defs) {
        if ($d.kind == "manual") {
            $used[$d.name] = true;
        }
    }
    # label -> note id for numbered notes, "#name" -> label, and the anonymous
    # auto-numbered and symbol labels in order.
    def byLabel as map of string to string init {};
    def byAutoName as map of string to string init {};
    def anonAuto as list of string init [];
    def symbols as list of string init [];
    def symbolIds as list of string init [];
    def next as int init 1;
    # The k-th symbol label is k // 10 + 1 characters, written on the note and
    # on the one reference that takes it.
    def chars as int init 0;
    for (def d in $defs) {
        def label as string init $d.name;
        def id as string init "";
        if ($d.kind == "symbol") {
            def nth as int init len($symbols) + 1;
            $label = symbolLabel($nth - 1);
            $chars = $chars + 2 * len($label);
            if ($chars > MAX_EXPANDED) {
                rstLimit("document too large (footnote symbols over {MAX_EXPANDED} characters)");
            }
            $refs = reserveId($refs, "footnote-sym-{$nth}");
            $id = $refs.lastId;
            $symbols[] = $label;
            $symbolIds[] = $id;
        } else {
            if ($d.kind != "manual") {
                $next = nextFreeNumber($used, $next);
                $label = "{$next}";
                $used[$label] = true;
            }
            $refs = reserveId($refs, "footnote-" + $label);
            $id = $refs.lastId;
            if (maps.has($byLabel, $label)) {
                $refs = refDiag(
                    $refs,
                    "warning",
                    $d.line,
                    "Duplicate footnote label: \"" + $label + "\".");
            } else {
                $byLabel[$label] = $id;
            }
        }
        if ($d.kind == "auto") {
            $anonAuto[] = $label;
        }
        if ($d.kind == "autolabel") {
            if (maps.has($byAutoName, normName($d.name))) {
                $refs = refDiag(
                    $refs,
                    "warning",
                    $d.line,
                    "Duplicate footnote label: \"#" + $d.name + "\".");
            } else {
                $byAutoName[normName($d.name)] = $label;
            }
        }
        $refs.noteLabelByKey[$d.key] = $label;
        $refs.noteByKey[$d.key] = $id;
    }
    $refs = pairFootRefs($refs, $byLabel, $byAutoName, $anonAuto, $symbols, $symbolIds);
    $refs = pairAnonymous($refs);
    return $refs;
}

func pairFootRefs(
    refs as Refs,
    byLabel as map of string to string,
    byAutoName as map of string to string,
    anonAuto as list of string,
    symbols as list of string,
    symbolIds as list of string) { # lint-disable: L205
    def nAuto as int init 0;
    def nSym as int init 0;
    # note id -> id of its first reference
    def firstRef as map of string to string init {};
    for (def k in 0..len($refs.footRefs)) {
        def r as FootRef init $refs.footRefs[$k];
        def label as string init "";
        if ($r.name == "#") {
            if ($nAuto < len($anonAuto)) {
                $label = $anonAuto[$nAuto];
            }
            $nAuto = $nAuto + 1;
        } elseif ($r.name == "*") {
            if ($nSym < len($symbols)) {
                $label = $symbols[$nSym];
            }
            $nSym = $nSym + 1;
        } elseif (strings.startsWith($r.name, "#")) {
            def auto as string init normName($r.name[1..]);
            if (maps.has($byAutoName, $auto)) {
                $label = $byAutoName[$auto];
            }
        } elseif (maps.has($byLabel, $r.name)) {
            $label = $r.name;
        }
        if ($label == "") {
            $refs = refDiag(
                $refs,
                "error",
                $r.line,
                "Unknown footnote reference: \"[" + $r.name + "]_\".");
            continue;
        }
        def noteId as string init "";
        if ($r.name == "*") {
            $noteId = $symbolIds[$nSym - 1];
        } else {
            $noteId = $byLabel[$label];
        }
        $refs = reserveId($refs, "footnote-reference-{$k + 1}");
        def refId as string init $refs.lastId;
        $refs.noteByKey[$r.key] = $noteId;
        $refs.noteLabelByKey[$r.key] = $label;
        $refs.refIdByKey[$r.key] = $refId;
        if (not maps.has($firstRef, $noteId)) {
            $firstRef[$noteId] = $refId;
        }
    }
    def defs as list of FootDef init $refs.footDefs;
    for (def d in $defs) {
        def id as string init $refs.noteByKey[$d.key];
        if (maps.has($firstRef, $id)) {
            $refs.backrefByKey[$d.key] = $firstRef[$id];
        }
    }
    return $refs;
}

func pairAnonymous(refs as Refs) { # lint-disable: L205
    def nr as int init len($refs.anonRefs);
    def nt as int init len($refs.anonTargets);
    if ($nr != $nt) {
        # On the line of the first one left over.
        def at as int init 0;
        if ($nr > $nt) {
            $at = $refs.anonRefLines[$nt];
        } else {
            $at = $refs.anonTargetLines[$nr];
        }
        $refs = refDiag(
            $refs,
            "error",
            $at,
            "Anonymous hyperlink mismatch: {$nr} references but {$nt} targets.");
    }
    for (def k in 0..$nr) {
        if ($k < $nt) {
            $refs.anonByKey[$refs.anonRefs[$k]] = $refs.anonTargets[$k];
        }
    }
    return $refs;
}

# lookupName resolves a normalised reference name to a URI or "#id": explicit
# targets first, then section titles, following indirect targets. "" when the
# name is unknown or the chain loops.
func lookupName(refs as Refs, name as string) {
    def cur as string init $name;
    for (def hop in 0..MAX_INDIRECT) {
        def v as string init "";
        if (maps.has($refs.named, $cur)) {
            $v = $refs.named[$cur];
        } elseif (maps.has($refs.implicit, $cur)) {
            $v = $refs.implicit[$cur];
        } else {
            return "";
        }
        if (not strings.startsWith($v, "=")) {
            return $v;
        }
        $cur = $v[1..];
    }
    return "";
}

# --- resolving ------------------------------------------------------------

func linkNode(url as string, kids as list of doctree.Node) {
    def n as doctree.Node init withChildren("link", $kids);
    $n.url = $url;
    return $n;
}

func rawText(r as doctree.Node) {
    return textOf($r.attrs["raw"]);
}

# resolveKids rebuilds a child list with every placeholder resolved; `key` is
# the key of the node holding it. It reads the old tree and builds a new one,
# so no subtree is copied more than once.
func resolveKids(kids as list of doctree.Node, refs as Refs, depth as int, key as string) {
    def out as list of doctree.Node init [];
    # The id of the internal target waiting for its element.
    def pending as string init "";
    for (def k in 0..len($kids)) {
        def kind as string init $kids[$k].kind;
        if ($kind == "rst_target") {
            if ($kids[$k].lang == "internal" and $pending == "") {
                # A target chained to one with a URI has no id.
                $pending = maps.get($refs.idByKey, childKey($key, $k), "");
            }
            continue;
        }
        if ($kind == "rst_subst") {
            continue;
        }
        if ($kind == "rst_ref") {
            for (def x in resolveRef($kids[$k], $refs, $depth, childKey($key, $k))) {
                $out[] = $x;
            }
            continue;
        }
        if ($kind == "rst_itarget") {
            def span as doctree.Node init withChildren("span", [textOf($kids[$k].text)]);
            $span.attrs = {"id": $refs.idByKey[childKey($key, $k)], "class": "target"};
            $out[] = $span;
            continue;
        }
        if ($pending == "" or $kind == "rst_diag") {
            # The common case appends the rebuilt node straight away: holding it
            # in a local first would copy the whole subtree.
            $out[] = resolveNode($kids[$k], $refs, $depth, childKey($key, $k));
            continue;
        }
        def node as doctree.Node init resolveNode($kids[$k], $refs, $depth, childKey($key, $k));
        if (not maps.has($node.attrs, "id")) {
            $node.attrs["id"] = $pending;
        }
        $pending = "";
        $out[] = $node;
    }
    if ($pending != "") {
        # A target with nothing after it still needs an anchor.
        def anchor as doctree.Node init mk("container");
        $anchor.attrs = {"id": $pending};
        $out[] = $anchor;
    }
    return $out;
}

func resolveNode(n as doctree.Node, refs as Refs, depth as int, key as string) {
    if (len($n.children) == 0 and not maps.has($n.attrs, "rst-kind")) {
        return $n;
    }
    def attrs as map of string to string init $n.attrs;
    if (maps.has($attrs, "rst-kind")) {
        $attrs = noteAttrs($n, $refs, $key);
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
        attrs: $attrs,
        children: resolveKids($n.children, $refs, $depth, $key),
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
}

# noteAttrs gives a footnote or citation definition its final label, id and
# backlink, and drops the parser's bookkeeping attributes.
func noteAttrs(n as doctree.Node, refs as Refs, key as string) {
    def out as map of string to string init {};
    for (def k in maps.keys($n.attrs)) {
        if (not strings.startsWith($k, "rst-")) {
            $out[$k] = $n.attrs[$k];
        }
    }
    if ($n.kind == "citation") {
        $out["label"] = $n.attrs["rst-name"];
        $out["id"] = $refs.noteByKey[$key];
        return $out;
    }
    $out["label"] = $refs.noteLabelByKey[$key];
    $out["id"] = $refs.noteByKey[$key];
    if (maps.has($refs.backrefByKey, $key)) {
        $out["backref"] = $refs.backrefByKey[$key];
    }
    return $out;
}

func resolveRef(r as doctree.Node, refs as Refs, depth as int, key as string) {
    match ($r.lang) {
        when "named", "alias" { return namedLink($r, $r.text, $refs); }
        when "embedded", "embedded_anon" { return [linkNode($r.url, $r.children)]; }
        when "anon" { return anonLink($r, $refs, $key); }
        when "footnote" { return [noteRef($r, $refs, $key)]; }
        when "citation" { return citationRef($r, $refs); }
        when "subst" { return substitute($r, $refs, $depth, $key); }
    }
    return [rawText($r)];
}

func namedLink(r as doctree.Node, name as string, refs as Refs) {
    def url as string init lookupName($refs, $name);
    if ($url == "") {
        return [
            diagNode("error", $r.level, "Unknown target name: \"" + $name + "\"."),
            rawText($r)
        ];
    }
    return [linkNode($url, $r.children)];
}

func anonLink(r as doctree.Node, refs as Refs, key as string) {
    if (not maps.has($refs.anonByKey, $key)) {
        # The mismatch is already reported once for the whole document.
        return [rawText($r)];
    }
    def target as string init $refs.anonByKey[$key];
    if (strings.startsWith($target, "=")) {
        return namedLink($r, $target[1..], $refs);
    }
    return [linkNode($target, $r.children)];
}

func noteRef(r as doctree.Node, refs as Refs, key as string) {
    if (not maps.has($refs.refIdByKey, $key)) {
        return rawText($r);
    }
    def n as doctree.Node init mk("footnote_ref");
    $n.text = $refs.noteLabelByKey[$key];
    $n.url = "#" + $refs.noteByKey[$key];
    $n.attrs = {"id": $refs.refIdByKey[$key]};
    return $n;
}

func citationRef(r as doctree.Node, refs as Refs) {
    def norm as string init normName($r.text);
    if (not maps.has($refs.citations, $norm)) {
        return [
            diagNode("error", $r.level, "Unknown target name: \"" + $norm + "\"."),
            rawText($r)
        ];
    }
    def n as doctree.Node init mk("citation_ref");
    $n.text = $r.text;
    $n.url = "#" + $refs.citations[$norm];
    return [$n];
}

# substitute replaces a substitution reference with its definition (matched
# exactly, then case-insensitively), itself resolved, and links it when the
# reference ends in `_` / `__`.
func substitute(r as doctree.Node, refs as Refs, depth as int, key as string) {
    def name as string init $r.text;
    if (not maps.has($refs.substs, $name)) {
        $name = substByCase($refs, $r.text);
    }
    if ($name == "") {
        return [
            diagNode("error", $r.level, "Undefined substitution referenced: \"" + $r.text + "\"."),
            rawText($r)
        ];
    }
    if ($depth >= MAX_SUBST_DEPTH) {
        return [
            diagNode(
                "error",
                $r.level,
                "Circular substitution definition referenced: \"" + $r.text + "\"."),
            rawText($r)
        ];
    }
    def kids as list of doctree.Node init resolveKids(
        $refs.substs[$name],
        $refs,
        $depth + 1,
        $refs.substKeys[$name]);
    def suffix as string init $r.attrs["suffix"];
    if ($suffix == "_") {
        return linkSubstitution($r, normName($r.text), $refs, $kids);
    }
    if ($suffix == "__" and maps.has($refs.anonByKey, $key)) {
        def target as string init $refs.anonByKey[$key];
        if (strings.startsWith($target, "=")) {
            return linkSubstitution($r, $target[1..], $refs, $kids);
        }
        return [linkNode($target, $kids)];
    }
    return $kids;
}

# linkSubstitution links a substitution's nodes to the target `name`; an
# unknown one is reported and leaves them as they are.
func linkSubstitution(
    r as doctree.Node,
    name as string,
    refs as Refs,
    kids as list of doctree.Node) {
    def url as string init lookupName($refs, $name);
    if ($url == "") {
        return [
            diagNode("error", $r.level, "Unknown target name: \"" + $name + "\"."),
            withChildren("span", $kids)
        ];
    }
    return [linkNode($url, $kids)];
}

# refTarget is the URL the reference `r` with the key `key` links to, "" when
# it has none, does not resolve or carries its own.
func refTarget(r as doctree.Node, refs as Refs, key as string) as string {
    def suffix as string init $r.attrs["suffix"];
    if ($r.lang == "named" or $r.lang == "alias") {
        return lookupName($refs, $r.text);
    }
    if ($suffix == "_") {
        return lookupName($refs, normName($r.text));
    }
    if ($r.lang == "anon" or $suffix == "__") {
        def target as string init maps.get($refs.anonByKey, $key, "");
        if (strings.startsWith($target, "=")) {
            return lookupName($refs, $target[1..]);
        }
        return $target;
    }
    return "";
}

# What a piece of the tree stands for once its substitutions are replaced:
# nodes, and characters of text and URLs.
def struct Cost {
    nodes as int,
    chars as int
};

# substCost is what `kids` stand for once each substitution reference in them
# is replaced (`key` the key of the node holding them), `sizes` holding each
# definition's cost one nesting level further down. Definitions themselves
# (dropped from the output) cost nothing. It stops adding once past a limit, so
# the sums cannot overflow.
func substCost(
    kids as list of doctree.Node,
    refs as Refs,
    sizes as map of string to Cost,
    key as string) {
    def total as Cost;
    for (def k in 0..len($kids)) {
        if ($kids[$k].kind == "rst_subst") {
            continue;
        }
        if ($kids[$k].kind == "rst_ref" and $kids[$k].lang == "subst") {
            def name as string init $kids[$k].text;
            if (not maps.has($sizes, $name)) {
                $name = substByCase($refs, $name);
            }
            if ($name == "") {
                $total.nodes = $total.nodes + 2;
            } else {
                $total.nodes = $total.nodes + $sizes[$name].nodes;
                $total.chars = $total.chars + $sizes[$name].chars;
            }
        } else {
            $total.nodes = $total.nodes + 1;
            $total.chars = $total.chars + len($kids[$k].text) + len($kids[$k].url);
            if (len($kids[$k].children) > 0) {
                def sub as Cost init substCost(
                    $kids[$k].children,
                    $refs,
                    $sizes,
                    childKey($key, $k));
                $total.nodes = $total.nodes + $sub.nodes;
                $total.chars = $total.chars + $sub.chars;
            }
        }
        if ($kids[$k].kind == "rst_ref") {
            $total.chars = $total.chars + len(refTarget($kids[$k], $refs, childKey($key, $k)));
        }
        if ($total.nodes > MAX_NODES or $total.chars > MAX_EXPANDED) {
            return $total;
        }
    }
    return $total;
}

# checkExpansion refuses, before anything is expanded, a document whose
# references would write in more than MAX_EXPANDED characters of target URLs,
# or whose substitutions would expand past that or past MAX_NODES: definitions
# that each use the next several times grow exponentially with the nesting
# depth. The cost of a substitution is computed level by level: it starts from
# a reference at MAX_SUBST_DEPTH, which becomes a diagnostic and its raw text,
# and takes one round for each of the MAX_SUBST_DEPTH levels (0 to
# MAX_SUBST_DEPTH - 1) `substitute` expands.
func checkExpansion(doc as doctree.Node, refs as Refs) {
    def chars as int init 0;
    for (def name in $refs.nameUses) {
        $chars = $chars + $refs.nameUses[$name] * len(lookupName($refs, $name));
        if ($chars > MAX_EXPANDED) {
            rstLimit("document too large (references expand past {MAX_EXPANDED} characters)");
        }
    }
    if (len($refs.substs) == 0) {
        return;
    }
    def sizes as map of string to Cost init {};
    for (def name in $refs.substs) {
        $sizes[$name] = Cost{nodes: 2, chars: 0};
    }
    for (def round in 0..MAX_SUBST_DEPTH) {
        def next as map of string to Cost init {};
        for (def name in $refs.substs) {
            $next[$name] = substCost($refs.substs[$name], $refs, $sizes, $refs.substKeys[$name]);
        }
        $sizes = $next;
    }
    def total as Cost init substCost($doc.children, $refs, $sizes, "");
    if ($total.nodes > MAX_NODES) {
        rstLimit("document too large (substitutions expand past {MAX_NODES} nodes)");
    }
    if ($total.chars > MAX_EXPANDED) {
        rstLimit("document too large (substitutions expand past {MAX_EXPANDED} characters)");
    }
}

# substByCase is the name of the first definition that differs from `name` in
# case only, or "".
func substByCase(refs as Refs, name as string) {
    return maps.get($refs.substLower, strings.lower($name), "");
}
