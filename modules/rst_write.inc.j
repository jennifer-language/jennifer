# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# rst_write.inc.j - the reStructuredText writer (`write`, M31.5). Included
# (textual splice) into rst.j; it declares no `use` of its own and relies on
# the includer's imports, on doc_write_shared.inc.j, which rst.j splices in too,
# and on rst.j's helpers (`parse`, `compactItems`, `compactDescs`,
# `compactCell`, `symbolLabel`, `slugOf`, `targetId`,
# `classNames`, `enumText`, `rstWriteFail`, `LINK_RE`, `START_PRECEDERS`,
# `END_FOLLOWERS`, `OPENERS`, `CLOSERS`, `ADMONITIONS`, `ADORNMENT`, `ENUM_RE`,
# `ENUM_PARENS_RE`, `OPTION_RE`). Private to the rst module but for its
# exported names.
#
# reST inline markup does not nest and is recognised by its context, so every
# styled run, literal, role and reference is checked to hold plain text, and an
# escaped space (`\ `, which reads as nothing) goes where a start- or
# end-string would otherwise not be one. Section titles exist only at the top
# level, their levels follow from the order adornment styles first appear, and
# a lone title (and subtitle) become the document's title: the writer keeps to
# that, and reads its output back to check it, under either onLoss.
# lint-disable-file: L201

# The state of a write, passed down by value. `lost` collects the losses under
# onLoss "drop"; a channel, as its copies share what is sent.
def struct RwCtx {
    refuse as bool,
    where as string,
    width as int,
    bullet as string,
    chars as string,
    subtitle as bool,
    lost as channel of RwLoss,
    hook as func(doctree.Node) as string
};

# The default adornment of each section level (the title's first; a subtitle
# takes the second and pushes the rest down one).
def const RW_CHARS as string init "=-~^\"'+";
# The marker of a place where a paragraph may wrap (see markdown's writer).
def const RW_BREAK as string init "";

# A loss under onLoss "drop": `at` is the pointer of what is left out (a heading
# level's instead takes `level`). `write` takes all the losses of one pass out
# of the tree and writes again, so what is written is always read back.
def struct RwLoss {
    kind as string,
    message as string,
    at as string,
    level as int
};

def const RW_LOSS as string init "rst-write-loss";

# rwLose refuses a construct: kind "doctree" under onLoss "refuse"; under "drop"
# it records the loss and returns, and the output is not used.
func rwLose(ctx as RwCtx, at as string, msg as string) {
    rwLoseLevel($ctx, $at, $msg, 0);
}

# rwLoseLevel refuses a heading's level (`at` ends in `/level`): under "drop"
# the heading takes `level` instead, which rst can write.
func rwLoseLevel(ctx as RwCtx, at as string, msg as string, level as int) {
    def m as string init $ctx.where + ": " + $at + ": " + $msg;
    if ($ctx.refuse) {
        throw Error{kind: "doctree", message: $m + " (onLoss \"refuse\")"};
    }
    def l as RwLoss init RwLoss{
        kind: RW_LOSS,
        message: $m + " (onLoss \"drop\")",
        at: $at,
        level: $level
    };
    if (channel.size($ctx.lost) >= WD_LOSS_BATCH) {
        # Enough for one pass: `write` catches this one.
        throw $l;
    }
    channel.send($ctx.lost, $l);
}

# rwHeadings checks the levels of the top-level headings: the reader numbers
# them by the order their adornments appear, so the first is level 1 and each
# at most one deeper than the one before; and a lone title followed by a lone
# level-2 heading would be read as the title and subtitle.
func rwHeadings(kids as list of doctree.Node, ctx as RwCtx) {
    def prev as int init 0;
    for (def k in 0..len($kids)) {
        if ($kids[$k].kind != "heading") {
            continue;
        }
        def lvl as int init $kids[$k].level;
        if ($lvl > $prev + 1) {
            def msg as string init
                "rst reads a section title at most one level below the one before";
            if ($prev == 0) {
                $msg = "rst reads the first section title as level 1";
            }
            rwLoseLevel($ctx, "/root/children/{$k}/level", $msg, $prev + 1);
            $lvl = $prev + 1;
        }
        if (firstClass($kids[$k]) == "title" and
            not ($k == 0 and $lvl == 1 and countDepth($kids, 1) == 1)) {
            rwLose(
                $ctx,
                "/root/children/{$k}/attrs/class",
                "rst gives the class title to a lone level-1 title opening the document only");
        }
        $prev = $lvl;
    }
    if (not $ctx.subtitle and len($kids) > 1 and $kids[0].kind == "heading" and
        $kids[0].level == 1 and countDepth($kids, 1) == 1 and $kids[1].kind == "heading" and
        $kids[1].level == 2 and countDepth($kids, 2) == 1) {
        rwLoseLevel(
            $ctx,
            "/root/children/1/level",
            "rst reads a lone level-2 title after a lone title as the subtitle",
            1);
    }
}

# rwMeta checks that the document's metadata is what the reader takes from
# the tree written: the title from a lone level-1 title opening it, the
# subtitle and the bibliographic fields from their blocks (docMeta).
func rwMeta(t as doctree.Node, ctx as RwCtx) {
    def kids as list of doctree.Node init $t.children;
    def m as doctree.Meta init docMeta($t);
    $m.title = "";
    if (len($kids) > 0 and $kids[0].kind == "heading" and $kids[0].level == 1 and
        countDepth($kids, 1) == 1) {
        $m.title = doctree.text($kids[0]);
    }
    def why as string init "rst writes a document's title as its lone level-1 title, opening it";
    if ($t.meta.title != "" and $t.meta.title != $m.title) {
        rwLose($ctx, "/root/meta/title", $why);
    }
    $why = "rst writes a document's metadata as the subtitle and docinfo it reads it from";
    if ($t.meta.subtitle != "" and $t.meta.subtitle != $m.subtitle) {
        rwLose($ctx, "/root/meta/subtitle", $why);
    }
    if (len($t.meta.authors) > 0 and $t.meta.authors != $m.authors) {
        rwLose($ctx, "/root/meta/authors", $why);
    }
    if ($t.meta.date != "" and $t.meta.date != $m.date) {
        rwLose($ctx, "/root/meta/date", $why);
    }
    if (len($t.meta.keywords) > 0 and $t.meta.keywords != $m.keywords) {
        rwLose($ctx, "/root/meta/keywords", $why);
    }
    for (def k in lists.sort(maps.keys($t.meta.extra))) {
        if (not maps.has($m.extra, $k) or $m.extra[$k] != $t.meta.extra[$k]) {
            def tok as string init strings.replace(strings.replace($k, "~", "~0"), "/", "~1");
            rwLose($ctx, "/root/meta/extra/" + $tok, $why);
        }
    }
}

# rwDropAll is the tree without what the losses of one pass name (wdDropAll),
# eased (rwEase). What the reader derives from the parts dropped follows them: a
# classifier left empty goes with its delimiter, and a document's metadata read
# from its title and docinfo is read again.
func rwDropAll(t as doctree.Node, losses as list of RwLoss) as WdDropped {
    def derive as bool init $t.kind == "document" and $t.meta == docMeta($t);
    def set as doctree.Node init $t;
    def ats as list of string init [];
    for (def l in $losses) {
        if (strings.startsWith($l.at, "/root/meta")) {
            $derive = false;
        }
        if ($l.at == "/root/level") {
            $set.level = $l.level;
        } elseif ($l.level > 0) {
            $set.children[convert.toInt(strings.split($l.at, "/")[3])].level = $l.level;
        } else {
            $ats[] = $l.at;
        }
    }
    def out as WdDropped init wdDropAll($set, $ats);
    if ($out.empty) {
        return $out;
    }
    if ($out.tree == $t) {
        throw Error{kind: "doctree", message: $losses[0].message + ": nothing to leave out"};
    }
    $out.tree = rwEased($out.tree);
    if ($derive) {
        $out.tree.meta = docMeta($out.tree);
    }
    return $out;
}

# rwEased is a tree with rwEase and rwNotes applied, spaces for its line breaks,
# in normal form. Beside
# extension nodes, whose hook may write notes of its own, the notes stay.
func rwEased(t as doctree.Node) as doctree.Node {
    $t = rwEase($t);
    $t.children = wdSpaced($t.children);
    if (not rwHasExtension($t)) {
        $t = rwNotes($t);
    }
    return rwPruneClassifiers(doctree.normalize($t));
}

# rwImage is the image a node is or, with the image's link in `target`, links:
# reST writes an image as a block, its link as an option.
def struct RwImage {
    ok as bool,
    img as doctree.Node,
    target as string
};

func rwImageOf(n as doctree.Node) as RwImage {
    if ($n.kind == "image") {
        return RwImage{ok: true, img: $n, target: ""};
    }
    if ($n.kind == "link" and len($n.children) == 1 and $n.children[0].kind == "image" and
        $n.title == "" and len($n.attrs) == 0 and not regex.matches('[\s`<>]|^$|_$', $n.url)) {
        return RwImage{ok: true, img: $n.children[0], target: $n.url};
    }
    return RwImage{ok: false, img: $n, target: ""};
}

# rwPaired is a definition list's children as reST writes them, each term with
# one definition: a term without one gets an empty one, and a second one goes
# on in the first.
func rwPaired(kids as list of doctree.Node) as list of doctree.Node {
    def out as list of doctree.Node init [];
    def prev as string init "";
    for (def c in $kids) {
        if ($prev == "def_term" and $c.kind == "def_term") {
            $out[] = mk("def_desc");
        }
        if ($prev == "def_desc" and $c.kind == "def_desc") {
            def at as int init len($out) - 1;
            $out[$at].children = lists.concat(
                wdParagraphs($out[$at].children, rwIsInline),
                wdParagraphs($c.children, rwIsInline));
            continue;
        }
        $out[] = $c;
        $prev = $c.kind;
    }
    if ($prev == "def_term") {
        $out[] = mk("def_desc");
    }
    return $out;
}

# rwShaped is a tree in the shape the reader gives it: the inline content of a
# body is a paragraph, but a lone paragraph of a cell, or of each item of a
# simple list or each definition of a list, is its bare content. Both hold the
# same, so neither is a loss.
func rwShaped(n as doctree.Node) as doctree.Node {
    if (len($n.children) == 0) {
        return $n;
    }
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        $kids[] = rwShaped($c);
    }
    if (lists.contains(RW_BODIES, $n.kind)) {
        $kids = wdParagraphs($kids, rwIsInline);
    }
    match ($n.kind) {
        when "list" { $kids = compactItems($kids); }
        when "definition_list" { $kids = compactDescs($kids); }
        when "cell" { $kids = compactCell($kids); }
    }
    $n.children = $kids;
    return $n;
}

def const RW_BODIES as list of string init [
    "document",
    "item",
    "def_desc",
    "cell",
    "quote",
    "admonition",
    "footnote",
    "citation",
    "topic",
    "container",
    "legend"
];

# rwNotes is the tree with the footnote labels reST can give: a number of its
# own, or the symbol of its turn (`[*]`: the k-th such note takes the k-th
# symbol, and the k-th such reference is to it). A note with another label takes
# the next free number. A reference to no note goes.
func rwNotes(t as doctree.Node) as doctree.Node {
    if (not wdHasNotes($t)) {
        return $t;
    }
    def ns as WdNotes;
    $ns = rwNotesOf($t, "footnote", $ns);
    def cites as WdNotes;
    $cites = rwNotesOf($t, "citation", $cites);
    def refs as list of int init [];
    $refs = rwNoteRefs($t, $ns, $refs);
    # The notes labelled with symbols, in order, and whether they fit.
    def symbols as list of int init [];
    def fit as bool init true;
    def used as map of string to bool init {};
    for (def k in 0..len($ns.all)) {
        def label as string init doctree.attr($ns.all[$k], "label");
        if (not regex.matches('^[0-9]+$', $label)) {
            $fit = $fit and $label == symbolLabel(len($symbols));
            $symbols[] = $k;
        } else {
            $used[$label] = true;
        }
    }
    def nth as int init 0;
    for (def k in $refs) {
        if (lists.contains($symbols, $k)) {
            $fit = $fit and $symbols[$nth] == $k;
            $nth = $nth + 1;
            if ($nth == len($symbols)) {
                break;
            }
        }
    }
    def labels as list of string init [];
    def own as map of string to bool init {};
    def next as int init 1;
    for (def n in $ns.all) {
        def label as string init doctree.attr($n, "label");
        def number as bool init regex.matches('^[0-9]+$', $label);
        if (maps.has($own, $label) or (not $number and not $fit)) {
            $next = nextFreeNumber($used, $next);
            $label = "{$next}";
            $used[$label] = true;
        }
        $own[$label] = true;
        $labels[] = $label;
    }
    def at as channel of int init channel.make(1);
    channel.send($at, 0);
    return rwRelabeled($t, $ns, $cites, $labels, $at);
}

# rwNotesOf adds the notes of `kind` under `n` to `ns`. Call it as
# `$ns = rwNotesOf($n, $kind, $ns);`.
func rwNotesOf(n as doctree.Node, kind as string, ns as WdNotes) as WdNotes { # lint-disable: L205
    for (def c in $n.children) {
        if ($c.kind == $kind) {
            $ns = wdAddNote($ns, $c);
        }
        if (len($c.children) > 0) {
            $ns = rwNotesOf($c, $kind, $ns);
        }
    }
    return $ns;
}

# rwNoteRefs adds the index of the footnote each reference under `n` names to
# `into`. Call it as `$refs = rwNoteRefs($n, $ns, $refs);`.
func rwNoteRefs(n as doctree.Node, ns as WdNotes, into as list of int) as list of int { # lint-disable: L205
    for (def c in $n.children) {
        if ($c.kind == "footnote_ref") {
            $into[] = wdNoteOf($ns, $c);
        } elseif (len($c.children) > 0) {
            $into = rwNoteRefs($c, $ns, $into);
        }
    }
    return $into;
}

# rwRelabeled gives each footnote its label of `labels` (`at` counts them, in
# the order of rwNotesOf) and each reference that of its note, and leaves out a
# reference to no note.
func rwRelabeled(
    n as doctree.Node,
    ns as WdNotes,
    cites as WdNotes,
    labels as list of string,
    at as channel of int) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "footnote") {
            def k as int init channel.recv($at);
            channel.send($at, $k + 1);
            $c.attrs["label"] = $labels[$k];
        } elseif ($c.kind == "footnote_ref") {
            def k as int init wdNoteOf($ns, $c);
            if ($k < 0) {
                continue;
            }
            $c.text = $labels[$k];
            $c.url = "#" + doctree.attr($ns.all[$k], "id");
        } elseif ($c.kind == "citation_ref" and wdNoteOf($cites, $c) < 0) {
            continue;
        }
        if (len($c.children) > 0) {
            $c = rwRelabeled($c, $ns, $cites, $labels, $at);
        }
        $kids[] = $c;
    }
    $n.children = $kids;
    return $n;
}

# rwEase rewrites what rst has no form for but whose text it can write: a span
# but a classifier or target becomes its content, the spaces at the ends of
# inline markup move out of it, an image linked inside a run of text becomes its
# alt text, and a definition list pairs its terms and definitions (rwPaired).
func rwEase(n as doctree.Node) as doctree.Node {
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "span" and doctree.extensionName($c) == "" and
            attrOf($c, "class") != "target" and
            not ($n.kind == "def_term" and strings.startsWith(attrOf($c, "class"), "classifier"))) {
            for (def k in rwEase($c).children) {
                $kids[] = $k;
            }
            continue;
        }
        if ($c.kind == "link" and
            (not rwImageOf($c).ok or (len($n.children) > 1 and $n.kind != "figure"))) {
            for (def k in 0..len($c.children)) {
                if ($c.children[$k].kind == "image") {
                    $c.children[$k] = textOf($c.children[$k].text);
                }
            }
            $c = doctree.normalize($c);
        }
        def p as RwPlain init rwPlain($c);
        if (not $p.ok or $p.text == "" or
            not lists.contains(
            [
                "strong",
                "emphasis",
                "cite",
                "subscript",
                "superscript",
                "abbr",
                "link"
            ],
            $c.kind)) {
            $kids[] = rwEase($c);
            continue;
        }
        def bare as string init strings.trim($p.text);
        def from as int init strings.indexOf($p.text, $bare);
        if ($bare == "") {
            $kids[] = textOf($p.text);
            continue;
        }
        if ($from > 0) {
            $kids[] = textOf($p.text[..$from]);
        }
        $c.children = [textOf($bare)];
        $kids[] = $c;
        if ($from + len($bare) < len($p.text)) {
            $kids[] = textOf($p.text[$from + len($bare)..]);
        }
    }
    if ($n.kind == "definition_list") {
        $kids = rwPaired($kids);
    }
    $n.children = $kids;
    return $n;
}

# rwPruneClassifiers takes out every empty classifier with its delimiter and
# the space between them.
func rwPruneClassifiers(n as doctree.Node) as doctree.Node {
    def kids as list of doctree.Node init [];
    def k as int init 0;
    while ($k < len($n.children)) {
        def c as doctree.Node init $n.children[$k];
        if ($n.kind == "def_term" and $k + 2 < len($n.children) and
            attrOf($c, "class") == "classifier-delimiter" and
            attrOf($n.children[$k + 2], "class") == "classifier" and
            len($n.children[$k + 2].children) == 0) {
            $k = $k + 3;
            continue;
        }
        $kids[] = rwPruneClassifiers($c);
        $k = $k + 1;
    }
    $n.children = $kids;
    return $n;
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

# rwTextProblem is "" when text can be written in reST, else why not: line
# ends, tabs and form feeds are rewritten by the reader.
func rwTextProblem(s as string) as string {
    if (regex.matches('[\t\n\x0b\f\r]', $s)) {
        return "reST text cannot hold a line end, tab or form feed";
    }
    if (strings.contains($s, RW_BREAK)) {
        return "reST text cannot hold U+E000";
    }
    return "";
}

# rwLinkLike reports whether text holds what rst would read as a standalone
# link, which rwText escapes.
func rwLinkLike(s as string) as bool {
    return (strings.contains($s, ":") or strings.contains($s, "@")) and regex.matches(LINK_RE, $s);
}

# rwText writes text: backslash, `*`, backtick, `_` and `|` are escaped (and
# `:` and `@` in a term or in text rst would read a link in), a
# single space between two words is a wrap marker. A space marks a break
# after a non-space and before a letter or digit; two passes, as a match
# consumes the word on its right. Escaping after that changes no space's
# neighbours (an escaped character is neither space nor letter), and text
# holds no U+E000 (rwTextProblem).
def const RW_BREAK_AT as string init '([^ ]) ([\pL\pN])';
def const RW_BREAK_TO as string init '${1}' + RW_BREAK + '${2}';

func rwText(s as string, term as bool) as string {
    def t as string init regex.replace(
        RW_BREAK_AT,
        regex.replace(RW_BREAK_AT, $s, RW_BREAK_TO),
        RW_BREAK_TO);
    if ($term or rwLinkLike($s)) {
        # An escaped `:` or `@` ends any scheme and address: no standalone
        # link is read.
        return regex.replace('[\\*`_|:@]', $t, '\${0}');
    }
    return regex.replace('[\\*`_|]', $t, '\${0}');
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
        # The first character written depends on the first one only.
        return rwFirst(rwText(rwFirst($n.text), false));
    }
    return "\\";
}

func rwInlines(ns as list of doctree.Node, ctx as RwCtx, at as string, term as bool) as string {
    def ats as list of string init [];
    for (def k in 0..len($ns)) {
        $ats[] = $at + "/children/{$k}";
    }
    return rwInlinesAt($ns, $ctx, $ats, $term);
}

# rwInlinesAt is rwInlines with each node's own pointer in `ats` (a run that
# starts inside its container, or a classifier's text).
func rwInlinesAt(
    ns as list of doctree.Node,
    ctx as RwCtx,
    ats as list of string,
    term as bool) as string {
    def out as list of string init [];
    def last as string init "";
    def n as int init len($ns);
    for (def k in 0..$n) {
        def next as string init "";
        if ($k + 1 < $n) {
            $next = rwEdgeOf($ns[$k + 1]);
        }
        def piece as string init rwInline($ns[$k], $ctx, $last, $next, $ats[$k], $term);
        if ($piece != "") {
            $out[] = $piece;
            $last = rwLast($piece);
        }
    }
    return strings.join($out, "");
}

# rwMathRoleOk reports whether the math role reads `tex` back: its text is
# kept as written, so no backtick in it may end the role (one followed by
# white space, the end or an END_FOLLOWERS character) and it cannot end in an
# escape. The context after the role does not matter: rwWrapped puts an
# escaped space there when it would.
func rwMathRoleOk(tex as string) as bool {
    if (not strings.contains($tex, "`") and not strings.endsWith($tex, "\\")) {
        return true;
    }
    def ns as list of doctree.Node init inlineNodes(":math:`" + $tex + "`", 0, 0);
    return len($ns) == 1 and $ns[0].kind == "math_inline" and $ns[0].text == $tex;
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
            if (not $pt.ok or not rwContentOk($pt.text) or strings.contains($pt.text, RW_BREAK)) {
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
            if (len($n.attrs) > 0) {
                rwLose(
                    $ctx,
                    $at + "/attrs",
                    "rst writes a literal with a class in an option list only");
                return "";
            }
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
            if (not rwContentOk($n.text) or not rwMathRoleOk($n.text)) {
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
            def label as string init rwNoteLabel($n.kind == "footnote_ref", $n.text);
            if ($label == "") {
                rwLose($ctx, $at, "a note label cannot be this text");
                return "";
            }
            return rwWrapped("[" + $label + "]_", $label, $prev, $next);
        }
        when "span" {
            if ($pt.ok and rwContentOk($pt.text) and attrOf($n, "class") == "target" and
                len($n.attrs) == 2 and attrOf($n, "id") == targetId($pt.text)) {
                return rwWrapped("_`" + rwEscape($pt.text) + "`", rwFirst($pt.text), $prev, $next);
            }
            rwLose(
                $ctx,
                $at,
                "rst writes a span of class target whose id is that of its text only");
            return "";
        }
    }
    rwLose($ctx, $at, "rst has no " + $n.kind + " here");
    return "";
}

# rwNoteLabel is a note's label as reST writes it, "" when it cannot: a
# footnote's number, or `*` for its symbol; a citation's name.
func rwNoteLabel(footnote as bool, label as string) as string {
    if (not $footnote) {
        if (regex.matches('^[\pL\pN]+(?:[-._+:][\pL\pN]+)*$', $label)) {
            return $label;
        }
        return "";
    }
    if (regex.matches('^[0-9]+$', $label)) {
        return $label;
    }
    if ($label != "" and lists.contains(FOOTNOTE_SYMBOLS, $label[..1])) {
        return "*";
    }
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
        # A first line of one repeated punctuation character would be an
        # adornment: it takes the next word too.
        if (len($cur) + 1 + len($w) > $width and (len($lines) > 0 or adornChar($cur) == "")) {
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
    def ats as list of string init [];
    for (def k in 0..len($ns)) {
        $ats[] = $at + "/children/{$k}";
    }
    return rwRunAt($ns, $ctx, $at, $ats, $width);
}

# rwRunAt is rwRun with each node's own pointer in `ats`; `at` names the run
# as a whole (a tight body's run: its first node).
func rwRunAt(
    ns as list of doctree.Node,
    ctx as RwCtx,
    at as string,
    ats as list of string,
    width as int) as string {
    if (len($ns) == 1) {
        def im as RwImage init rwImageOf($ns[0]);
        if ($im.ok) {
            return rwImage($im, $ctx, $ats[0]);
        }
    }
    def raw as string init rwInlinesAt($ns, $ctx, $ats, false);
    if ($raw == "") {
        return "";
    }
    # A space at either end is kept by an escape: `\ ` (an escaped space reads
    # as nothing) before it, `\` (an escaped line end) after it.
    def lead as bool init rwFirst($raw) == " ";
    def trail as bool init rwLast($raw) == " ";
    if ((rwIsSpace(rwFirst($raw)) and not $lead) or (rwIsSpace(rwLast($raw)) and not $trail)) {
        rwLose($ctx, $at, "a reST paragraph cannot start or end with white space but a space");
        return "";
    }
    if (strings.endsWith($raw, "::")) {
        $raw = $raw[..len($raw) - 1] + "\\:";
    }
    def out as string init rwWrap($raw, $width);
    if ($lead) {
        $out = "\\ " + $out;
    } elseif ($ns[0].kind == "text") {
        $out = rwLineStart($out);
    }
    if ($trail) {
        $out = $out + "\\";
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
    if ($s == "") {
        return strings.trimRight($first);
    }
    def pad as string init strings.replicate(" ", len($first));
    def body as string init rwIndent($s, $pad);
    if (strings.startsWith($body, $pad)) {
        return $first + $body[len($pad)..];
    }
    return strings.trimRight($first) + "\n" + $body;
}

# rwHangFree is rwHang for a body whose indent the reader takes from the
# lines after its first (a field, an option, a note): when none of them is
# at the body's column 0, they would read dedented, so the body goes below
# `first` instead, indented as far.
func rwHangFree(s as string, first as string) as string {
    def lines as list of string init strings.split($s, "\n");
    for (def l in $lines[1..]) {
        if ($l != "" and not rwIsSpace(rwFirst($l))) {
            return rwHang($s, $first);
        }
    }
    if (len($lines) == 1) {
        return rwHang($s, $first);
    }
    return strings.trimRight($first) + "\n" + rwIndent($s, strings.replicate(" ", len($first)));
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

# rwBlocks writes a body: its blocks, a run of inline content as a paragraph,
# and before a block the target (`.. _id:`) and `.. class::` the reader takes
# its id and classes from. A lone root block comes with `at` "".
func rwBlocks(
    ns as list of doctree.Node,
    ctx as RwCtx,
    at as string,
    width as int,
    top as bool) as string {
    def parts as list of string init [];
    def prev as string init "";
    def run as list of doctree.Node init [];
    def runAts as list of string init [];
    def k as int init 0;
    while ($k < len($ns)) {
        def b as doctree.Node init $ns[$k];
        def here as string init $at + "/children/{$k}";
        if ($at == "") {
            $here = "/root";
        }
        if (rwIsInline($b)) {
            $run[] = $b;
            $runAts[] = $here;
            $k = $k + 1;
            continue;
        }
        if (len($run) > 0) {
            $parts[] = rwRunAt($run, $ctx, $runAts[0], $runAts, $width);
            $run = [];
            $runAts = [];
            $prev = "paragraph";
        }
        def pre as RwPrefix init rwPrefix($b, $ctx, $here, $top);
        def s as string init "";
        if ($b.kind == "container" and len($b.children) == 0 and len($pre.node.attrs) == 0 and
            len($pre.lines) == 1 and $k == len($ns) - 1) {
            # A target that ends a body: the reader anchors it on an empty
            # container.
            $parts[] = $pre.lines[0];
            $k = $k + 1;
            continue;
        }
        if ($b.kind == "math") {
            def m as RwMath init rwMathRun($ns, $k, $ctx, $at);
            $s = $m.text;
            $k = $m.next;
        } else {
            $s = rwBlock($pre.node, $ctx, $here, $width, $top);
            $k = $k + 1;
        }
        if ($s == "") {
            if (doctree.extensionName($b) == "" or $ctx.hook == null) {
                # Nothing written reads back as nothing: a block left empty
                # (by a drop, say) cannot be written.
                rwLose($ctx, $here, "rst has no empty " + $b.kind);
            }
            continue;
        }
        for (def l in $pre.lines) {
            $parts[] = $l;
        }
        if (len($pre.lines) > 0) {
            $prev = "target";
        }
        if ($b.kind == "quote" and (rwAbsorbs($prev) or $prev == "quote") and
            not rwQuoteDirective($pre.node)) {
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
        $parts[] = rwRunAt($run, $ctx, $runAts[0], $runAts, $width);
    }
    return strings.join($parts, "\n\n");
}

# What goes before a block: the lines of its target and class directive, and
# the block less the id and classes they carry.
def struct RwPrefix {
    lines as list of string,
    node as doctree.Node
};

# rwOwnIdKinds give themselves an id when read (a section from its title, a
# note from its label), so a target before one adds nothing.
def const RW_OWN_ID as list of string init ["heading", "footnote", "citation"];

# rwOwnClass is the part of a block's class its own markup writes: the class a
# directive's `:class:` option or its form gives (a field list, an epigraph,
# a `::` block), the first of its words or all of them. The rest goes to a
# `.. class::` before the block.
func rwOwnClass(n as doctree.Node) as string {
    def cls as string init doctree.attr($n, "class");
    def first as string init strings.split($cls, " ")[0];
    match ($n.kind) {
        when "heading" { if ($first == "title") {
            return $first;
        }
        return ""; }
        when "definition_list" {
            if (lists.contains(["field-list", "docinfo", "option-list"], $first)) {
                return $first;
            }
            return "";
        }
        when "quote" {
            if (lists.contains(["epigraph", "highlights", "pull-quote"], $first)) {
                return $first;
            }
            return "";
        }
        when "code" {
            if ($first == "doctest-block" or ($first == "literal-block" and $n.lang == "")) {
                return $first;
            }
            return $cls;
        }
        when "paragraph", "list", "line_block", "table", "html_block", "footnote", "citation" {
            return "";
        }
    }
    return $cls;
}

# rwPrefix is what a block needs before it: `.. _id:` for an id the reader
# would give it from a target (the name is the id itself, which the reader's
# rule, targetId, must give back), and `.. class::` for the classes its own
# markup does not write.
func rwPrefix(n as doctree.Node, ctx as RwCtx, at as string, top as bool) as RwPrefix {
    def out as RwPrefix init RwPrefix{lines: [], node: $n};
    if (len($n.attrs) == 0) {
        return $out;
    }
    # The reader gives a subtitle its class and its id.
    def subtitle as bool init $n.kind == "paragraph" and $top and $ctx.subtitle and
        firstClass($n) == "subtitle";
    if (maps.has($n.attrs, "id") and not $subtitle and not lists.contains(RW_OWN_ID, $n.kind)) {
        def id as string init $n.attrs["id"];
        if (targetId($id) != $id) {
            rwLose(
                $ctx,
                $at + "/attrs/id",
                "rst gives an id that is a target's name in lowercase letters, digits and " +
                    "hyphens only");
        }
        $out.lines[] = ".. _" + $id + ":";
        $out.node.attrs = maps.delete($out.node.attrs, "id");
    }
    if (maps.has($n.attrs, "class") and $n.kind != "thematic_break") {
        def own as string init rwOwnClass($n);
        if ($subtitle) {
            $own = "subtitle";
        }
        def cls as string init $n.attrs["class"];
        if ($own != $cls) {
            def extra as string init strings.trim($cls[len($own)..]);
            if (not strings.startsWith($cls, $own) or not rwClassOk($extra)) {
                rwLose($ctx, $at + "/attrs/class", "a class directive's class reads back changed");
            }
            $out.lines[] = ".. class:: " + $extra;
            if ($own == "") {
                $out.node.attrs = maps.delete($out.node.attrs, "class");
            } else {
                $out.node.attrs["class"] = $own;
            }
        }
    }
    return $out;
}

# rwQuoteDirective reports whether a quote is written as a directive (an
# epigraph, highlights or pull-quote), which no block before it takes in.
func rwQuoteDirective(n as doctree.Node) as bool {
    return maps.has($n.attrs, "class");
}

# A run of math nodes written as one directive, and the index after it.
def struct RwMath {
    text as string,
    next as int
};

# rwMathRun writes the math node at `k` and the ones after it that the same
# directive reads back: the reader makes a node of each blank-line-separated
# block of a math directive's content, each with its class (the first alone
# with the id), and dedents the content as a whole, so a block's indent is
# kept when another one starts at column 0.
func rwMathRun(ns as list of doctree.Node, k as int, ctx as RwCtx, at as string) as RwMath {
    def first as doctree.Node init $ns[$k];
    def attrs as map of string to string init $first.attrs;
    if (maps.has($attrs, "id")) {
        $attrs = maps.delete($attrs, "id");
    }
    def j as int init $k + 1;
    while ($j < len($ns) and $ns[$j].kind == "math" and $ns[$j].attrs == $attrs) {
        $j = $j + 1;
    }
    def texts as list of string init [];
    def flush as bool init false;
    for (def x in $k..$j) {
        def here as string init $at + "/children/{$x}";
        if ($at == "") {
            $here = "/root";
        }
        def text as string init $ns[$x].text;
        if (not rwMathText($text)) {
            rwLose($ctx, $here + "/text", "rst's math directive cannot hold this TeX");
        }
        if (rwLiteral($text)) {
            $flush = true;
        }
        $texts[] = $text;
    }
    if (not $flush) {
        def here as string init $at + "/children/{$k}";
        if ($at == "") {
            $here = "/root";
        }
        rwLose($ctx, $here + "/text", "rst's math directive dedents this TeX");
    }
    def mopts as list of string init [];
    if (maps.has($attrs, "class")) {
        if (not rwClassOk($attrs["class"])) {
            rwLose(
                $ctx,
                $at + "/children/{$k}/attrs/class",
                "a directive's class reads back changed");
        }
        $mopts[] = ":class: " + $attrs["class"];
    }
    return RwMath{text: rwDirective("math", "", $mopts, strings.join($texts, "\n\n")), next: $j};
}

# rwMathText reports whether TeX is one block of a math directive: lines
# without tabs or white space at their ends, no blank line, no blank line at
# either end. Its indent is checked on the run (rwMathRun).
func rwMathText(text as string) as bool {
    if ($text == "" or regex.matches('[\t\x0b\f\r]', $text) or
        regex.matches('[ \pZ](\n|$)', $text) or regex.matches('\n\s*\n', $text)) {
        return false;
    }
    def lines as list of string init strings.split($text, "\n");
    return $lines[0] != "" and $lines[len($lines) - 1] != "";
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
            if (regex.matches('[\sA-Z]', $n.lang)) {
                rwLose($ctx, $at + "/lang", "rst writes a code block's language in lowercase");
                return "";
            }
            def copts as list of string init [];
            if (maps.has($n.attrs, "class")) {
                if (not rwClassOk($n.attrs["class"])) {
                    rwLose($ctx, $at + "/attrs/class", "a directive's class reads back changed");
                    return "";
                }
                $copts[] = ":class: " + $n.attrs["class"];
            }
            return rwDirective("code", $n.lang, $copts, $n.text);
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
            $label = rwNoteLabel($n.kind == "footnote", $label);
            if ($label == "") {
                rwLose($ctx, $at + "/attrs/label", "a note label cannot be this text");
                return "";
            }
            def body as string init rwBlocks($n.children, $ctx, $at, 0, false);
            return rwHangFree($body, ".. [" + $label + "] ");
        }
        when "admonition", "topic", "rubric", "container", "figure", "toc" {
            return rwDirectiveNode($n, $ctx, $at, $width);
        }
    }
    rwLose($ctx, $at, "rst has no " + $n.kind);
    return "";
}

func rwParagraph(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    if (len($n.attrs) > 0) {
        rwLose($ctx, $at + "/attrs", "rst writes no attribute of this paragraph");
        return "";
    }
    return rwRun($n.children, $ctx, $at, $width);
}

# rwImageOptions are an image's options: its alt text (when it is not the
# URL), its size and its link. `at` is the pointer of the image or its link.
func rwImageOptions(im as RwImage, ctx as RwCtx, at as string) as list of string {
    def out as list of string init [];
    def img as doctree.Node init $im.img;
    if ($im.target != "") {
        $out[] = ":target: " + $im.target;
        $at = $at + "/children/0";
    }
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

func rwImage(im as RwImage, ctx as RwCtx, at as string) as string {
    def opts as list of string init rwImageOptions($im, $ctx, $at);
    if (len($opts) == 1 and $opts[0] == "?") {
        return "";
    }
    return rwDirective("image", $im.img.url, $opts, "");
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
        if (not regex.matches('^[0-9]{1,9}$', $n.attrs["start"])) {
            rwLose($ctx, $at + "/attrs/start", "a list starts at a whole number of up to 9 digits");
            return "";
        }
        $ord = convert.toInt($n.attrs["start"]);
    }
    def bullet as string init $ctx.bullet;
    def items as list of string init [];
    def k as int init 0;
    for (def item in $n.children) {
        def marker as string init $bullet;
        if ($n.ordered) {
            $marker = enumText($ord + $k, $seq, "period");
            if ($marker == "." or $marker == "" or $ord + $k > 999999999) {
                rwLose($ctx, $at + "/children/{$k}", "this enumerator has no reST form");
                $k = $k + 1;
                continue;
            }
        }
        def body as string init rwBlocks(
            $item.children,
            $ctx,
            $at + "/children/{$k}",
            rwInner($width, len($marker) + 1),
            false);
        $items[] = rwHang($body, $marker + " ");
        $k = $k + 1;
    }
    return strings.join($items, "\n\n");
}

# rwPairs checks that a definition list's terms and definitions alternate.
func rwPairs(n as doctree.Node, ctx as RwCtx, at as string) {
    def prev as string init "def_desc";
    for (def k in 0..len($n.children)) {
        def here as string init $at + "/children/{$k}";
        def kind as string init $n.children[$k].kind;
        if ($kind == $prev) {
            if ($kind == "def_desc") {
                rwLose($ctx, $here, "rst writes one definition after each term");
            } else {
                rwLose(
                    $ctx,
                    $here,
                    "rst writes a definition after each term, this is a second term");
            }
        }
        $prev = $kind;
    }
    if ($prev == "def_term") {
        def last as int init len($n.children) - 1;
        rwLose($ctx, $at + "/children/{$last}", "rst writes a definition after each term");
    }
}

func rwDefList(n as doctree.Node, ctx as RwCtx, at as string, width as int) as string {
    rwPairs($n, $ctx, $at);
    def cls as string init doctree.attr($n, "class");
    def field as bool init $cls == "field-list" or $cls == "docinfo";
    if ($cls == "option-list" and len($n.attrs) == 1) {
        return rwOptionList($n, $ctx, $at);
    }
    if (len($n.attrs) > 0 and not $field) {
        rwLose(
            $ctx,
            $at + "/attrs",
            "rst writes a definition list of class field-list, docinfo or option-list only");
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
            continue;
        }
        def body as string init rwBlocks($c.children, $ctx, $here, 0, false);
        if ($field) {
            $parts[] = rwHangFree($body, ":" + $term + ": ");
        } else {
            $parts[] = $term + "\n" + rwIndent(rwNonEmpty($body), "   ");
        }
        $term = "";
    }
    return strings.join($parts, "\n\n");
}

# rwNonEmpty is a body that reads back empty when it is: an empty comment
# (a definition or an option's description needs a line).
func rwNonEmpty(body as string) as string {
    if ($body == "") {
        return "..";
    }
    return $body;
}

# rwOptionList writes an option list: each item's options (code spans of
# class "option", joined by ", "), two spaces and its description, which
# hangs under its first line.
func rwOptionList(n as doctree.Node, ctx as RwCtx, at as string) as string {
    def parts as list of string init [];
    def group as string init "";
    def k as int init 0;
    for (def c in $n.children) {
        def here as string init $at + "/children/{$k}";
        $k = $k + 1;
        if ($c.kind == "def_term") {
            $group = rwOptionGroup($c, $ctx, $here);
            continue;
        }
        $parts[] = rwHangFree(
            rwNonEmpty(rwBlocks($c.children, $ctx, $here, 0, false)),
            $group + "  ");
    }
    return strings.join($parts, "\n\n");
}

# rwOptionGroup is an option-list item's options as written.
func rwOptionGroup(t as doctree.Node, ctx as RwCtx, at as string) as string {
    def opts as list of string init [];
    def k as int init 0;
    for (def c in $t.children) {
        def even as bool init $k % 2 == 0;
        if (($even and
            ($c.kind != "codespan" or $c.attrs != {"class": "option"} or
            not regex.matches('^' + OPTION_RE + '$', $c.text))) or
            (not $even and ($c.kind != "text" or $c.text != ", "))) {
            rwLose(
                $ctx,
                $at + "/children/{$k}",
                "an option list's options are options joined by \", \"");
            return "";
        }
        if ($even) {
            $opts[] = $c.text;
        }
        $k = $k + 1;
    }
    if (len($opts) == 0 or $k % 2 == 0) {
        rwLose($ctx, $at, "an option list's item names an option");
        return "";
    }
    return strings.join($opts, ", ");
}

# rwTerm writes a definition's term (with its classifiers) or a field's name,
# one line.
func rwTerm(t as doctree.Node, ctx as RwCtx, at as string, field as bool) as string {
    def parts as list of string init [];
    def plain as list of doctree.Node init [];
    def plainAts as list of string init [];
    def k as int init 0;
    while ($k < len($t.children)) {
        def c as doctree.Node init $t.children[$k];
        if ($c.kind == "span" and doctree.attr($c, "class") == "classifier-delimiter" and
            not $field and
            $k + 2 < len($t.children) and $t.children[$k + 1].kind == "text" and
            $t.children[$k + 1].text == " " and doctree.attr($t.children[$k + 2], "class") ==
            "classifier") {
            $parts[] = rwInlinesAt($plain, $ctx, $plainAts, true);
            $plain = $t.children[$k + 2].children;
            $plainAts = [];
            for (def j in 0..len($plain)) {
                $plainAts[] = $at + "/children/{$k + 2}/children/{$j}";
            }
            $k = $k + 3;
            continue;
        }
        $plain[] = $c;
        $plainAts[] = $at + "/children/{$k}";
        $k = $k + 1;
    }
    $parts[] = rwInlinesAt($plain, $ctx, $plainAts, true);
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
            if (len($c.children) == 0) {
                rwLose($ctx, $here, "rst has no empty line_block");
                continue;
            }
            for (def l in strings.split(rwLineBlock($c, $ctx, $here), "\n")) {
                $lines[] = "|    " + $l[minInt(2, len($l))..];
            }
            continue;
        }
        def text as string init strings.replace(
            rwInlines($c.children, $ctx, $here, false),
            RW_BREAK,
            " ");
        # A space at either end is kept as in a paragraph (rwRun).
        def lead as bool init rwFirst($text) == " ";
        def trail as bool init rwLast($text) == " ";
        if ((rwIsSpace(rwFirst($text)) and not $lead) or
            (rwIsSpace(rwLast($text)) and not $trail)) {
            rwLose(
                $ctx,
                $here,
                "a line of a line block cannot start or end with white space but a space");
            continue;
        }
        if ($lead) {
            $text = "\\ " + $text;
        }
        if ($trail) {
            $text = $text + "\\";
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

# rwListTable writes a table with a title, which a grid table has no place for.
func rwListTable(n as doctree.Node, ctx as RwCtx, at as string, heads as int) as string {
    if (not rwArgOk($n.title)) {
        rwLose($ctx, $at + "/title", "a table's title is one trimmed line");
        return "";
    }
    def rows as list of string init [];
    def sep as string init "\n";
    for (def r in 0..len($n.children)) {
        def cells as list of string init [];
        for (def c in 0..len($n.children[$r].children)) {
            def body as string init rwBlocks(
                $n.children[$r].children[$c].children,
                $ctx,
                $at + "/children/{$r}/children/{$c}",
                0,
                false);
            if (strings.contains($body, "\n")) {
                $sep = "\n\n";
            }
            $cells[] = rwHang($body, "- ");
        }
        $rows[] = strings.join($cells, "\n");
    }
    # A blank line parts the items when one of them has several lines.
    def items as list of string init [];
    for (def r in $rows) {
        $items[] = rwHang(strings.replace($r, "\n- ", $sep + "- "), "* ");
    }
    return rwDirective(
        "list-table",
        $n.title,
        [":header-rows: {$heads}"],
        strings.join($items, $sep));
}

func rwTable(n as doctree.Node, ctx as RwCtx, at as string) as string {
    if (len($n.children) == 0 or len($n.children[0].children) == 0) {
        rwLose($ctx, $at, "a reST table needs a row with cells");
        return "";
    }
    def cols as int init len($n.children[0].children);
    def heads as int init 1;
    if (maps.has($n.attrs, "headerRows")) {
        if (not regex.matches('^[0-9]{1,9}$', $n.attrs["headerRows"])) {
            rwLose($ctx, $at + "/attrs/headerRows", "a table's header rows are a whole number");
            return "";
        }
        $heads = convert.toInt($n.attrs["headerRows"]);
    }
    if ($heads >= len($n.children) and $heads > 0) {
        rwLose($ctx, $at + "/attrs/headerRows", "a grid table's header rows leave no body row");
        return "";
    }
    if ($n.title != "") {
        return rwListTable($n, $ctx, $at, $heads);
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
            $r = $r + 1;
            continue;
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

# rwListDepth is how deep lists nest from `n` on.
func rwListDepth(n as doctree.Node) as int {
    def most as int init 0;
    for (def c in $n.children) {
        def deep as int init rwListDepth($c);
        if ($deep > $most) {
            $most = $deep;
        }
    }
    if ($n.kind == "list") {
        return $most + 1;
    }
    return $most;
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
            if (len($attrs) > 0) {
                rwLose($ctx, $at, "rst writes an admonition with no attribute but its class");
                return "";
            }
            def body as string init rwBlocks($n.children, $ctx, $at, $width, false);
            if (len($n.children) == 0) {
                # A lone escape is content that reads as nothing.
                $body = "\\";
            }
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
            def cls as string init doctree.attr($n, "class") + " ";
            if (len($attrs) == 0 and $n.title == "" and len($n.children) == 1 and
                $n.children[0].kind == "list" and strings.startsWith($cls, "contents local ")) {
                # A local contents list; the reader makes its links again.
                def rest as string init strings.trim($cls[len("contents local ")..]);
                def deep as int init rwListDepth($n.children[0]);
                $options = [":local:", ":depth: {$deep}"];
                if ($rest != "") {
                    $options[] = ":class: " + $rest;
                }
                return rwDirective("contents", "", $options, "");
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
    if (len($n.children) == 0 or not rwImageOf($n.children[0]).ok) {
        rwLose($ctx, $at, "a figure directive opens with its image");
        return "";
    }
    def im as RwImage init rwImageOf($n.children[0]);
    def options as list of string init rwImageOptions($im, $ctx, $at + "/children/0");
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
    return rwDirective("figure", $im.img.url, $options, strings.join($parts, "\n\n"));
}

