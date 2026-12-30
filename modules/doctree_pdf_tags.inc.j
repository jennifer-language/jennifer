# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# doctree_pdf_tags.inc.j - tagged PDF output (PDF/UA-1, M31.24). Included
# (textual splice) into doctree.j; it declares no `use` of its own and relies
# on the includer's imports (pdf, maps, regex, strings, convert) and helpers
# (Node, Layout, PdfOptions, treeFail, drawOn, jsonPointerToken). Private to
# the doctree module.
#
# With `PdfOptions.tagged` the layout builds the structure tree as it goes.
# A renderer opens the element of what it lays out (`tagOpen`) and closes it
# when done; the text, marker or picture it draws is marked content of the
# innermost open element (`markBegin`), begun at most once per element and
# page and ended when the element closes, another opens or the page ends.
# Rules, fills and grid lines are artifacts. Every helper does nothing for an
# untagged layout, whose output stays the same bytes. The lists are drained
# into the result after each top-level block, as the pages are.

# tagElem is a structure element of `tag` with nothing else set.
func tagElem(tag as string) as pdf.StructElem {
    return pdf.StructElem{tag: $tag, alt: "", id: "", lang: "", attrs: {}};
}

# tagOpen opens an element of `tag` as the next child of the innermost open
# one.
func tagOpen(state as Layout, tag as string) {
    $state = tagOpenElem($state, tagElem($tag));
    return $state;
}

func tagOpenElem(state as Layout, e as pdf.StructElem) {
    if (not $state.opts.tagged) {
        return $state;
    }
    $state = markEnd($state);
    def idx as int init $state.elemBase + len($state.elems);
    $state.elems[] = $e;
    def n as int init len($state.stack);
    if ($n > 0) {
        $state.kids[] = pdf.StructKid{elem: $state.stack[$n - 1], kind: "elem", ref: $idx, page: 0};
    }
    $state.stack[] = $idx;
    $state.tagStack[] = $e.tag;
    return $state;
}

# tagClose closes the innermost open element.
func tagClose(state as Layout) {
    if (not $state.opts.tagged) {
        return $state;
    }
    $state = markEnd($state);
    def n as int init len($state.stack);
    $state.stack = $state.stack[..$n - 1];
    $state.tagStack = $state.tagStack[..$n - 1];
    return $state;
}

# nextElem is the index the next element opened gets.
func nextElem(state as Layout) as int {
    return $state.elemBase + len($state.elems);
}

# markBegin begins the innermost open element's marked content on this page,
# unless it is begun already. Content drawn after it belongs to the element.
func markBegin(state as Layout) {
    if (not $state.opts.tagged or $state.marked) {
        return $state;
    }
    def n as int init len($state.stack);
    $state.page = pdf.beginTag($state.page, $state.tagStack[$n - 1], $state.mcid);
    $state.kids[] = pdf.StructKid{
        elem: $state.stack[$n - 1],
        kind: "mcid",
        ref: $state.mcid,
        page: $state.pageNo
    };
    $state.mcid = $state.mcid + 1;
    $state.marked = true;
    return $state;
}

# markEnd ends the marked content begun, if any.
func markEnd(state as Layout) {
    if ($state.marked) {
        $state.page = pdf.endTag($state.page);
        $state.marked = false;
    }
    return $state;
}

# artifactBegin / artifactEnd bracket what is not content: a fill, a rule,
# a grid line.
func artifactBegin(state as Layout) {
    if ($state.opts.tagged) {
        $state = markEnd($state);
        $state.page = pdf.beginArtifact($state.page);
    }
    return $state;
}

func artifactEnd(state as Layout) {
    if ($state.opts.tagged) {
        $state.page = pdf.endTag($state.page);
    }
    return $state;
}

# annotKid is the child that makes the next annotation drawn on the page
# being built a child of the element `elem` (a Link); the caller draws the
# annotation (with no text pending) and appends it in a tagged layout.
func annotKid(state as Layout, elem as int) as pdf.StructKid {
    return pdf.StructKid{
        elem: $elem,
        kind: "annot",
        ref: len($state.page.annots),
        page: $state.pageNo
    };
}

# The most characters of a link's text its alternative text repeats: each of
# its lines is an annotation that carries all of it.
def const MAX_LINK_ALT as int init 300;

# addAlt appends a word to the alternative text of the Link element `elem`,
# still in the block being laid out. `said` is how long the words before it are;
# past MAX_LINK_ALT the text ends in an ellipsis.
func addAlt(state as Layout, elem as int, said as int, word as string, joined as bool) {
    def i as int init $elem - $state.elemBase;
    if ($i < 0 or $i >= len($state.elems) or $said > MAX_LINK_ALT) {
        return $state;
    }
    def room as int init MAX_LINK_ALT - $said;
    def piece as string init $word;
    if (len($word) > $room and ($joined or $said == 0)) {
        $piece = $word[..$room] + "\u2026";
    } elseif (len($word) > $room) {
        $piece = "\u2026";
    }
    if ($state.elems[$i].alt != "" and not $joined) {
        $piece = " " + $piece;
    }
    $state.elems[$i].alt = $state.elems[$i].alt + $piece;
    return $state;
}

# listNumbering is the ListNumbering attribute of a list.
func listNumbering(n as Node) as string {
    if (not $n.ordered) {
        return "Disc";
    }
    match (listEnumType($n)) {
        when "a" { return "LowerAlpha"; }
        when "A" { return "UpperAlpha"; }
        when "i" { return "LowerRoman"; }
        when "I" { return "UpperRoman"; }
        else { return "Decimal"; }
    }
}

# blockTag is the element renderBlock opens for a block whose renderer does
# not open its own ("" for none).
func blockTag(kind as string) as string {
    match ($kind) {
        when "definition_list", "toc", "admonition", "line_block", "figure", "topic", "container" {
            return "Div";
        }
        when "table" { return "Table"; }
        when "quote" { return "BlockQuote"; }
    }
    return "";
}

# coveredSlots is the set of grid slots ("row col") a spanning cell covers
# beyond its own, in a table gridRows laid out (each spanning cell at its
# first slot; gridRows caps the slots).
func coveredSlots(t as Node) as map of string to bool {
    def out as map of string to bool init {};
    def r as int init 0;
    for (def row in $t.children) {
        def c as int init 0;
        for (def cell in $row.children) {
            if (not maps.has($out, "{$r} {$c}")) {
                def cs as int init spanOf($cell, "colspan");
                def rs as int init spanOf($cell, "rowspan");
                for (def dr in 0..$rs) {
                    for (def dc in 0..$cs) {
                        if ($dr > 0 or $dc > 0) {
                            $out["{$r + $dr} {$c + $dc}"] = true;
                        }
                    }
                }
            }
            $c = $c + 1;
        }
        $r = $r + 1;
    }
    return $out;
}

# cellElem is the element of the cell in slot `c` of a row: a header row's
# a TH with the column as its scope, another's a TD, with its spans.
func cellElem(row as Node, c as int, header as bool) as pdf.StructElem {
    def e as pdf.StructElem init tagElem("TD");
    if ($header) {
        $e = tagElem("TH");
        $e.attrs["Scope"] = "Column";
    }
    if ($c < len($row.children)) {
        def cs as int init spanOf($row.children[$c], "colspan");
        def rs as int init spanOf($row.children[$c], "rowspan");
        if ($cs > 1) {
            $e.attrs["ColSpan"] = "{$cs}";
        }
        if ($rs > 1) {
            $e.attrs["RowSpan"] = "{$rs}";
        }
    }
    return $e;
}

# decorative reports whether an image is marked decorative (attribute
# `decorative` "true"): in tagged output it is an artifact, with no alt text.
func decorative(n as Node) as bool {
    return maps.has($n.attrs, "decorative") and $n.attrs["decorative"] == "true";
}

# --- what tagged output refuses, before anything is laid out ---

# What checkTaggedAt carries down the tree: the last heading level met (0:
# none yet).
def struct TagCheck {
    level as int
};

# checkTaggedAt refuses what PDF/UA-1 does not allow and the tree decides: an
# image without alt text that is not marked decorative, a decorative one with
# alt text, a `decorative` other than "true" or "false", a first heading
# other than level 1 and a heading more than one level below the one before.
func checkTaggedAt(n as Node, at as string, tc as TagCheck) as TagCheck {
    def out as TagCheck init $tc;
    if ($n.kind == "image" or maps.has($n.attrs, "decorative")) {
        if (maps.has($n.attrs, "decorative") and
            not regex.matches('^(true|false)$', $n.attrs["decorative"])) {
            treeFail("doctree: tagged PDF: " + $at +
                ": decorative must be \"true\" or \"false\", got \"" +
                $n.attrs["decorative"] + "\"");
        }
        if ($n.kind == "image" and $n.text == "" and not decorative($n)) {
            treeFail("doctree: tagged PDF: " + $at + ": an image needs alt text (PDF/UA), or " +
                "the attribute decorative \"true\" when it is decoration");
        }
        if (decorative($n) and $n.text != "") {
            treeFail("doctree: tagged PDF: " + $at + ": a decorative image has no alt text");
        }
    }
    if ($n.kind == "heading") {
        if ($out.level == 0 and $n.level != 1) {
            treeFail("doctree: tagged PDF: " + $at + ": the first heading is level {$n.level}; " +
                "PDF/UA needs it to be level 1");
        }
        if ($n.level > $out.level + 1 and $out.level > 0) {
            treeFail("doctree: tagged PDF: " + $at + ": a level {$n.level} heading follows a " +
                "level {$out.level} one; PDF/UA does not allow a skipped level");
        }
        $out.level = $n.level;
    }
    def i as int init 0;
    for (def c in $n.children) {
        $out = checkTaggedAt($c, $at + "/children/{$i}", $out);
        $i = $i + 1;
    }
    return $out;
}

# checkTagged refuses a tree or options tagged output cannot write: the
# PDF/A level, the tree (checkTaggedAt), and a title or language missing.
func checkTagged(doc as Node, opts as PdfOptions) {
    if (not lists.contains(["", "2b"], $opts.pdfa)) {
        treeFail("doctree: PdfOptions.pdfa must be \"\" or \"2b\", got \"" + $opts.pdfa + "\"");
    }
    if (not $opts.tagged) {
        return;
    }
    checkTaggedAt($doc, "/root", TagCheck{level: 0});
    if ($opts.title == "" and $doc.meta.title == "") {
        treeFail("doctree: tagged PDF needs a title (PdfOptions.title or the document's " +
            "meta.title)");
    }
    if (not regex.matches('^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$', $doc.meta.lang)) {
        treeFail("doctree: tagged PDF needs the document's language as a BCP 47 tag " +
            "(meta.lang), got \"" + $doc.meta.lang + "\"");
    }
}

# checkEmbedded refuses a layout that drew in a standard-14 font when the
# output claims PDF/UA or PDF/A, both of which embed every font.
func checkEmbedded(pages as list of pdf.Page, opts as PdfOptions) {
    if (not $opts.tagged and $opts.pdfa == "") {
        return;
    }
    def roles as map of string to string init {};
    $roles[$opts.headingFont] = "heading";
    $roles[$opts.monoFont] = "mono";
    $roles[$opts.italicFont] = "italic";
    $roles[$opts.boldFont] = "bold";
    $roles[$opts.bodyFont] = "body";
    def p as int init 1;
    for (def pg in $pages) {
        for (def f in $pg.fonts) {
            def role as string init "a";
            if (maps.has($roles, $f)) {
                $role = "the " + $roles[$f];
            }
            treeFail("doctree: tagged and PDF/A output embed every font; page {$p} draws " +
                $role + " role in the standard-14 font " + $f + ": give the role an embedded " +
                "face (PdfOptions.bodyFace, ...)");
        }
        $p = $p + 1;
    }
}

# --- after the layout ---

# The structure tree a tagged layout built.
def struct TagTree {
    elems as list of pdf.StructElem,
    kids as list of pdf.StructKid
};

# prunedTags follows pruneLinks: a child naming an annotation taken off goes,
# one naming an annotation that moved follows it, and a Link left with no
# annotation is a Span.
func prunedTags(t as TagTree, moved as map of string to int) as TagTree {
    if (len($moved) == 0) {
        return $t;
    }
    def out as TagTree init TagTree{elems: $t.elems, kids: []};
    def annots as list of int init [];
    for (def e in $t.elems) {
        $annots[] = 0;
    }
    for (def k in $t.kids) {
        def kid as pdf.StructKid init $k;
        if ($kid.kind == "annot") {
            def key as string init "{$kid.page} {$kid.ref}";
            if (maps.has($moved, $key)) {
                if ($moved[$key] < 0) {
                    continue;
                }
                $kid.ref = $moved[$key];
            }
            $annots[$kid.elem] = $annots[$kid.elem] + 1;
        }
        $out.kids[] = $kid;
    }
    for (def i in 0..len($out.elems)) {
        if ($out.elems[$i].tag == "Link" and $annots[$i] == 0) {
            $out.elems[$i].tag = "Span";
            $out.elems[$i].alt = "";
        }
    }
    return $out;
}
